package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/gorilla/mux"
	"redirectpro/internal/abuse"
	"redirectpro/internal/admin"
	"redirectpro/internal/challenge"
	"redirectpro/internal/config"
	"redirectpro/internal/landing"
	"redirectpro/internal/links"
	"redirectpro/internal/middleware"
	"redirectpro/internal/notifications"
	"redirectpro/internal/redirect"
	"redirectpro/internal/safebrowsing"
	"redirectpro/internal/security"
	"redirectpro/internal/shortener"
	"redirectpro/internal/storage"
	"redirectpro/internal/webapp"
	"redirectpro/pkg/logger"
)

func main() {
	// Initialize logger
	log := logger.New("api")
	log.Info("Starting Link19 API service...")

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatal("Failed to load configuration: %v", err)
	}

	log.Info("Environment: %s", cfg.Environment)
	log.Info("Base URL: %s", cfg.GetBaseURL())

	// Connect to PostgreSQL
	postgres, err := storage.NewPostgresDB(cfg.PostgresURL)
	if err != nil {
		log.Fatal("Failed to connect to PostgreSQL: %v", err)
	}
	defer postgres.Close()
	log.Info("Connected to PostgreSQL")

	// Connect to Redis
	redis, err := storage.NewRedisClient(cfg.RedisURL, cfg.RedisPassword)
	if err != nil {
		log.Fatal("Failed to connect to Redis: %v", err)
	}
	defer redis.Close()
	log.Info("Connected to Redis")

	// Initialize middleware
	rateLimiter := middleware.NewRateLimiter(redis.GetClient())
	apiAuth := middleware.NewAPIKeyAuth()
	log.Info("Middleware initialized")

	// Initialize Anti-Abuse pipeline
	pipeline := abuse.NewPipeline(abuse.PipelineConfig{
		PhishTankAPIKey: cfg.PhishTankAPIKey,
	})
	if err := pipeline.Start(); err != nil {
		log.Fatal("Failed to start abuse pipeline: %v", err)
	}
	defer pipeline.Stop()
	log.Info("Anti-Abuse pipeline started")

	// Initialize Turnstile verifier (optional)
	var turnstile *security.TurnstileVerifier
	if cfg.TurnstileSecretKey != "" {
		turnstile = security.NewTurnstileVerifier(cfg.TurnstileSecretKey)
		log.Info("Turnstile verifier initialized")
	}

	// Initialize Nonce manager (optional)
	var nonceManager *security.NonceManager
	if cfg.NonceSecretKey != "" {
		nonceManager = security.NewNonceManager(security.NonceConfig{
			SecretKey: cfg.NonceSecretKey,
		}, redis.GetClient())
		log.Info("Nonce manager initialized")
	}

	// Create abuse middleware
	abuseMW := abuse.NewMiddleware(abuse.MiddlewareConfig{
		Pipeline:          pipeline,
		TurnstileVerifier: turnstile,
		NonceManager:      nonceManager,
	})

	// Initialize notification service (for sending Telegram notifications)
	var notificationService *notifications.Service
	if cfg.TelegramBotToken != "" {
		botAPI, err := tgbotapi.NewBotAPI(cfg.TelegramBotToken)
		if err != nil {
			log.Warn("Failed to initialize bot API for notifications: %v", err)
		} else {
			notificationService = notifications.New(postgres, botAPI, cfg.GetBaseURL())
			log.Info("Notification service initialized")
		}
	}

	// Initialize redirect handler
	handler := redirect.NewHandler(postgres, redis, cfg.GetBaseURL(), cfg, log)
	if notificationService != nil {
		handler.SetNotificationService(notificationService)
	}

	// Initialize landing handler
	landingHandler, err := landing.NewLandingHandler(cfg.TelegramBotUsername, cfg.GetBaseURL(), log)
	if err != nil {
		log.Fatal("Failed to initialize landing handler: %v", err)
	}
	log.Info("Landing handler initialized")

	// Initialize admin handler (with abuse pipeline for dashboard)
	adminHandler, err := admin.NewHandler(postgres, cfg, log, pipeline)
	if err != nil {
		log.Fatal("Failed to initialize admin handler: %v", err)
	}
	log.Info("Admin handler initialized")

	// Initialize human challenge middleware (Under Attack Mode)
	challengeMW, err := challenge.New(challenge.Config{
		TurnstileVerifier: turnstile,
		TurnstileSiteKey:  cfg.TurnstileSiteKey,
		SecretKey:         cfg.ChallengeSecretKey,
		Logger:            log,
		Enabled:           cfg.ChallengeEnabled,
	})
	if err != nil {
		log.Fatal("Failed to initialize challenge middleware: %v", err)
	}
	if cfg.ChallengeEnabled {
		log.Info("Human challenge (Under Attack Mode) ENABLED")
	}

	// Setup HTTP router
	router := mux.NewRouter()

	// Apply security headers to all responses
	router.Use(middleware.SecurityHeaders)

	// Apply human challenge middleware (if enabled)
	router.Use(challengeMW.Middleware)

	// Health check (no rate limit or auth)
	router.HandleFunc("/health", handler.HealthCheck).Methods("GET")

	// Human verification endpoint (for challenge middleware)
	router.HandleFunc("/verify-human", challengeMW.VerifyHandler).Methods("POST")

	// Landing page (exact path match)
	router.HandleFunc("/", landingHandler.ServeLanding).Methods("GET", "HEAD")

	// Nonce endpoint for CSRF protection
	router.HandleFunc("/api/nonce", abuseMW.NonceEndpoint).Methods("GET")

	// Public shorten endpoint (no auth, strict rate limit: 5 req/min)
	// With Anti-Abuse protection: URL check + optional Turnstile + Nonce
	publicShorten := router.PathPrefix("/shorten").Subrouter()
	publicShorten.Use(rateLimiter.Middleware(middleware.RateLimitConfig{
		Limit:  5,
		Window: time.Minute,
		KeyFunc: func(r *http.Request) string {
			return "public:" + middleware.GetClientIP(r)
		},
	}))
	// Apply abuse check middleware
	publicShorten.Handle("", abuseMW.CheckURL(http.HandlerFunc(handler.CreatePublicShortLink))).Methods("POST")

	// API routes with authentication and strict rate limiting
	api := router.PathPrefix("/api").Subrouter()
	api.Use(apiAuth.Middleware)
	api.Use(rateLimiter.Middleware(middleware.RateLimitConfig{
		Limit:  30,
		Window: time.Minute,
		KeyFunc: func(r *http.Request) string {
			return "api:" + middleware.GetClientIP(r)
		},
	}))
	api.HandleFunc("/shorten", handler.CreateShortLink).Methods("POST")
	api.HandleFunc("/stats/{code}", handler.GetStats).Methods("GET")

	// Admin routes with strict rate limiting for login (5 attempts per 5 minutes)
	adminRouter := router.PathPrefix("/admin").Subrouter()

	// Handle /admin (without trailing slash) - redirect to login or dashboard
	adminRouter.HandleFunc("", func(w http.ResponseWriter, r *http.Request) {
		// Check for session cookie
		_, err := r.Cookie("admin_session")
		if err != nil {
			// No session - redirect to login
			http.Redirect(w, r, "/admin/login", http.StatusFound)
			return
		}
		// Has session cookie - redirect to dashboard (AuthMiddleware will validate)
		http.Redirect(w, r, "/admin/", http.StatusFound)
	}).Methods("GET")

	adminLoginRouter := adminRouter.PathPrefix("/login").Subrouter()
	adminLoginRouter.Use(rateLimiter.Middleware(middleware.RateLimitConfig{
		Limit:  5,
		Window: 5 * time.Minute,
		KeyFunc: func(r *http.Request) string {
			return "admin_login:" + middleware.GetClientIP(r)
		},
	}))
	adminLoginRouter.HandleFunc("", adminHandler.Login).Methods("GET", "POST")
	adminLoginRouter.HandleFunc("/2fa", adminHandler.Login2FA).Methods("GET", "POST")
	adminRouter.HandleFunc("/logout", adminHandler.Logout).Methods("GET")

	// Admin protected routes
	adminProtected := adminRouter.PathPrefix("").Subrouter()
	adminProtected.Use(adminHandler.AuthMiddleware)
	adminProtected.HandleFunc("/", adminHandler.Dashboard).Methods("GET")  // Handle /admin/
	adminProtected.HandleFunc("/api/links", adminHandler.ListLinks).Methods("GET")
	adminProtected.HandleFunc("/api/links/bulk", adminHandler.BulkLinksAction).Methods("POST")
	adminProtected.HandleFunc("/api/links/{code}", adminHandler.EditLink).Methods("PATCH")
	adminProtected.HandleFunc("/api/links/{code}", adminHandler.DeleteLink).Methods("DELETE")
	adminProtected.HandleFunc("/api/links/{code}/block", adminHandler.BlockLink).Methods("POST")
	adminProtected.HandleFunc("/api/links/{code}/unblock", adminHandler.UnblockLink).Methods("POST")
	adminProtected.HandleFunc("/api/links/{code}/extend", adminHandler.ExtendLink).Methods("POST")
	adminProtected.HandleFunc("/api/links/{code}/restore", adminHandler.RestoreLink).Methods("POST")
	adminProtected.HandleFunc("/api/links/{code}/permanent", adminHandler.PermanentDeleteLink).Methods("DELETE")
	adminProtected.HandleFunc("/api/users", adminHandler.ListUsers).Methods("GET")
	adminProtected.HandleFunc("/api/users/{id}/block", adminHandler.BlockUser).Methods("POST")
	adminProtected.HandleFunc("/api/users/{id}/unblock", adminHandler.UnblockUser).Methods("POST")
	adminProtected.HandleFunc("/api/users/{id}/premium", adminHandler.GrantPremium).Methods("POST")
	adminProtected.HandleFunc("/api/users/{id}/revoke-premium", adminHandler.RevokePremium).Methods("POST")
	// Payments
	adminProtected.HandleFunc("/api/payments", adminHandler.ListPayments).Methods("GET")
	adminProtected.HandleFunc("/api/export/links", adminHandler.ExportLinks).Methods("GET")
	adminProtected.HandleFunc("/api/export/users", adminHandler.ExportUsers).Methods("GET")
	// Server management routes
	adminProtected.HandleFunc("/api/server/info", adminHandler.ServerInfo).Methods("GET")
	adminProtected.HandleFunc("/api/server/restart", adminHandler.RestartServer).Methods("POST")
	adminProtected.HandleFunc("/api/server/update", adminHandler.UpdateServer).Methods("POST")
	// Anti-Abuse dashboard endpoints
	adminProtected.HandleFunc("/api/abuse/status", adminHandler.AbuseStatus).Methods("GET")
	adminProtected.HandleFunc("/api/abuse/stats", adminHandler.AbuseStats).Methods("GET")
	adminProtected.HandleFunc("/api/abuse/reports", adminHandler.ListReports).Methods("GET")
	adminProtected.HandleFunc("/api/abuse/reports/{id}/resolve", adminHandler.ResolveReport).Methods("POST")
	adminProtected.HandleFunc("/api/abuse/sources/update", adminHandler.ForceUpdateSources).Methods("POST")
	// Current admin management
	adminProtected.HandleFunc("/api/me", adminHandler.GetCurrentAdmin).Methods("GET")
	adminProtected.HandleFunc("/api/me/password", adminHandler.ChangePassword).Methods("POST")
	adminProtected.HandleFunc("/api/me/2fa/setup", adminHandler.Setup2FA).Methods("POST")
	adminProtected.HandleFunc("/api/me/2fa/verify", adminHandler.Verify2FA).Methods("POST")
	adminProtected.HandleFunc("/api/me/2fa/disable", adminHandler.Disable2FA).Methods("POST")
	// Audit log
	adminProtected.HandleFunc("/api/audit", adminHandler.GetAuditLog).Methods("GET")
	log.Info("Admin routes configured")

	// WebApp routes (must be before catch-all redirect)
	webappHandler := webapp.NewHandler(cfg, postgres, redis)
	webappHandler.SetRateLimiter(rateLimiter)

	// Initialize LinkService for unified link creation (with Safe Browsing)
	linkService := links.NewService(links.Config{
		Postgres:   postgres,
		Redis:      redis,
		Validator:  shortener.NewValidator(),
		Generator:  shortener.NewGenerator(),
		SafeBrowse: safebrowsing.NewClient(cfg.SafeBrowsingAPIKey),
		Logger:     logger.New("links"),
		BaseURL:    cfg.GetBaseURL(),
	})
	webappHandler.SetLinkService(linkService)
	handler.SetLinkService(linkService)

	webappHandler.RegisterRoutes(router)
	log.Info("WebApp routes configured (with granular rate limits: 30/10/5 req/min)")

	// Redirect route with moderate rate limiting (100 req/min per IP)
	redirectRouter := router.PathPrefix("/").Subrouter()
	redirectRouter.Use(rateLimiter.Middleware(middleware.RateLimitConfig{
		Limit:  100,
		Window: time.Minute,
		KeyFunc: func(r *http.Request) string {
			return "redirect:" + middleware.GetClientIP(r)
		},
	}))
	redirectRouter.HandleFunc("/{code}", handler.Redirect).Methods("GET")

	// HTTP server
	addr := fmt.Sprintf(":%s", cfg.APIPort)
	server := &http.Server{
		Addr:         addr,
		Handler:      router,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start server in goroutine
	go func() {
		log.Info("API server listening on %s", addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("Server error: %v", err)
		}
	}()

	// Start soft-delete cleanup goroutine (runs every 24 hours)
	cleanupCtx, cleanupCancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()

		// Run immediately on startup, then every 24 hours
		for {
			count, err := postgres.CleanupSoftDeletedLinks(cleanupCtx)
			if err != nil {
				log.Error("Soft-delete cleanup failed: %v", err)
			} else if count > 0 {
				log.Info("Cleaned up %d soft-deleted links (older than 30 days)", count)
			}

			select {
			case <-ticker.C:
				// Continue to next cleanup
			case <-cleanupCtx.Done():
				log.Info("Soft-delete cleanup goroutine stopped")
				return
			}
		}
	}()
	log.Info("Soft-delete cleanup job started (runs every 24 hours)")

	// Start expiring links notification goroutine (runs every hour)
	expiringCtx, expiringCancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		// Run immediately on startup, then every hour
		for {
			count, err := postgres.NotifyExpiringLinks()
			if err != nil {
				log.Error("Expiring links notification failed: %v", err)
			} else if count > 0 {
				log.Info("Notified %d users about expiring links", count)
			}

			select {
			case <-ticker.C:
				// Continue to next check
			case <-expiringCtx.Done():
				log.Info("Expiring links notification goroutine stopped")
				return
			}
		}
	}()
	log.Info("Expiring links notification job started (runs every hour)")

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	// Stop background goroutines
	cleanupCancel()
	expiringCancel()

	log.Info("Shutting down server...")
	if err := server.Close(); err != nil {
		log.Error("Server shutdown error: %v", err)
	}

	log.Info("Server stopped")
}
