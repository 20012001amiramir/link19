package redirect

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"redirectpro/internal/apperror"
	"redirectpro/internal/config"
	"redirectpro/internal/links"
	"redirectpro/internal/notifications"
	"redirectpro/internal/response"
	"redirectpro/internal/safebrowsing"
	"redirectpro/internal/shortener"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// Handler handles HTTP redirect requests
type Handler struct {
	postgres           *storage.PostgresDB
	redis              *storage.RedisClient
	generator          *shortener.Generator
	validator          *shortener.Validator
	analytics          *Analytics
	smartLink          *SmartLink
	logger             *logger.Logger
	baseURL            string
	safeBrowsingClient *safebrowsing.Client
	config             *config.Config
	interstitial       *InterstitialRenderer
	warning            *WarningRenderer
	linkService        *links.Service
}

// SetLinkService sets the link service for unified link creation
func (h *Handler) SetLinkService(svc *links.Service) {
	h.linkService = svc
}

// SetNotificationService sets the notification service for analytics events
func (h *Handler) SetNotificationService(svc *notifications.Service) {
	h.analytics.SetNotificationService(svc)
}

// NewHandler creates a new redirect handler
func NewHandler(
	postgres *storage.PostgresDB,
	redis *storage.RedisClient,
	baseURL string,
	cfg *config.Config,
	log *logger.Logger,
) *Handler {
	// Initialize interstitial renderer
	interstitialRenderer, err := NewInterstitialRenderer()
	if err != nil {
		log.Fatal("Failed to initialize interstitial renderer: %v", err)
	}

	// Initialize warning renderer for quarantined/blocked links
	warningRenderer, err := NewWarningRenderer()
	if err != nil {
		log.Fatal("Failed to initialize warning renderer: %v", err)
	}

	return &Handler{
		postgres:           postgres,
		redis:              redis,
		generator:          shortener.NewGenerator(),
		validator:          shortener.NewValidator(),
		analytics:          NewAnalytics(postgres, redis),
		smartLink:          NewSmartLink(),
		logger:             log,
		baseURL:            baseURL,
		safeBrowsingClient: safebrowsing.NewClient(cfg.SafeBrowsingAPIKey),
		config:             cfg,
		interstitial:       interstitialRenderer,
		warning:            warningRenderer,
	}
}

// Redirect handles short URL redirect with interstitial for free users
func (h *Handler) Redirect(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Validate short code format
	if !h.generator.IsValidShortCode(shortCode) {
		http.Error(w, "Invalid short code", http.StatusBadRequest)
		return
	}

	// Always get from database to check blocked status (Redis cache doesn't have it)
	link, err := h.postgres.GetLink(shortCode)
	if err != nil {
		h.logger.Error("Database error: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if link == nil {
		http.Error(w, "Short URL not found", http.StatusNotFound)
		return
	}

	// Check link state and blocked status
	switch link.State {
	case "blocked":
		h.renderBlockedPage(w, "This link has been blocked")
		return
	case "quarantined":
		h.renderQuarantinedPage(w, r, link)
		return
	case "expired":
		h.renderExpiredPage(w, link.ShortCode)
		return
	case "deleted":
		http.Error(w, "Short URL not found", http.StatusNotFound)
		return
	}

	// Also check is_blocked flag (legacy)
	if link.IsBlocked {
		h.renderBlockedPage(w, "This link has been blocked")
		return
	}

	// Check if link owner is full-blocked
	if link.UserID > 0 {
		user, err := h.postgres.GetUser(link.UserID)
		if err != nil {
			h.logger.Error("Failed to get user for blocked check: %v", err)
		} else if user != nil && user.IsBlocked && user.BlockType == "full" {
			h.renderBlockedPage(w, "This link is unavailable")
			return
		}
	}

	longURL := link.LongURL
	smartConfig := link.SmartLinkConfig
	userID := link.UserID

	// Track click asynchronously
	go h.analytics.TrackClick(shortCode, r)

	// Handle smart links (with geo-targeting)
	if smartConfig != nil {
		// Get country from Cloudflare header (CF-IPCountry)
		country := r.Header.Get("CF-IPCountry")
		if country == "" {
			country = "Unknown"
		}
		targetURL := h.smartLink.ResolveURL(r.UserAgent(), country, smartConfig)
		if targetURL != "" && targetURL != link.LongURL {
			longURL = targetURL
			// Create smartlink triggered event (async)
			go h.createSmartLinkEvent(link, country, targetURL)
		}
	}

	// Check if interstitial should be shown
	if h.config.InterstitialEnabled {
		showInterstitial := false

		if userID == 0 {
			// Anonymous links always show interstitial
			showInterstitial = true
		} else {
			// Check if user is premium
			isPremium, err := h.checkUserPremiumStatus(userID)
			if err != nil {
				h.logger.Error("Failed to check user premium status: %v", err)
				// On error, default to premium behavior (graceful degradation)
				isPremium = true
			}
			showInterstitial = !isPremium
		}

		if showInterstitial {
			// Show interstitial page for free/anonymous users
			h.renderInterstitial(w, r, longURL)
			return
		}
	}

	// Premium users (or when interstitial disabled) get instant redirect
	http.Redirect(w, r, longURL, http.StatusFound)
}

// CreateShortLinkRequest represents request to create short link
type CreateShortLinkRequest struct {
	LongURL         string                    `json:"long_url"`
	UserID          int64                     `json:"user_id"`
	SmartLinkConfig *storage.SmartLinkConfig  `json:"smart_link_config,omitempty"`
}

// CreateShortLinkResponse represents response
type CreateShortLinkResponse struct {
	ShortCode string    `json:"short_code"`
	ShortURL  string    `json:"short_url"`
	LongURL   string    `json:"long_url"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateShortLink creates a new short link using LinkService (internal API)
func (h *Handler) CreateShortLink(w http.ResponseWriter, r *http.Request) {
	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	var req CreateShortLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	result, err := h.linkService.CreateLink(links.CreateLinkRequest{
		LongURL:         req.LongURL,
		UserID:          req.UserID,
		SmartLinkConfig: req.SmartLinkConfig,
	})
	if err != nil {
		response.Error(w, err)
		return
	}

	resp := CreateShortLinkResponse{
		ShortCode: result.ShortCode,
		ShortURL:  result.ShortURL,
		LongURL:   result.LongURL,
		CreatedAt: result.CreatedAt,
	}

	response.Created(w, resp)
}

// GetStats returns link statistics
func (h *Handler) GetStats(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	shortCode := vars["code"]

	stats, err := h.postgres.GetLinkStats(shortCode)
	if err != nil {
		h.logger.Error("Failed to get stats: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	if stats == nil {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	response.Success(w, stats)
}

// HealthCheck returns service health status
func (h *Handler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	health := map[string]string{
		"status": "ok",
		"time":   time.Now().Format(time.RFC3339),
	}

	// Check Redis
	if err := h.redis.Ping(); err != nil {
		health["redis"] = "error"
		health["status"] = "degraded"
	} else {
		health["redis"] = "ok"
	}

	response.Success(w, health)
}

// checkUserPremiumStatus checks if user has premium subscription
func (h *Handler) checkUserPremiumStatus(userID int64) (bool, error) {
	// Try Redis cache first (TTL: 5 minutes)
	cachedStatus, err := h.redis.GetUserSubscription(userID)
	if err != nil {
		h.logger.Error("Redis cache error for user %d: %v", userID, err)
	}

	if cachedStatus != nil {
		return *cachedStatus, nil
	}

	// Cache miss - query database
	user, err := h.postgres.GetUser(userID)
	if err != nil {
		return false, err
	}

	if user == nil {
		// User not found - treat as free tier
		return false, nil
	}

	isPremium := user.IsSubscribed()

	// Cache result (5 minutes TTL)
	_ = h.redis.CacheUserSubscription(userID, isPremium, 5*time.Minute)

	return isPremium, nil
}

// renderInterstitial renders the interstitial page for free users
func (h *Handler) renderInterstitial(w http.ResponseWriter, r *http.Request, targetURL string) {
	// Extract domain and protocol from target URL
	destinationDomain := targetURL
	isHTTPS := false

	if parsedURL, err := url.Parse(targetURL); err == nil {
		destinationDomain = parsedURL.Host
		// Remove www. prefix for cleaner display
		destinationDomain = strings.TrimPrefix(destinationDomain, "www.")
		isHTTPS = parsedURL.Scheme == "https"
	}

	data := InterstitialData{
		TargetURL:         targetURL,
		DestinationDomain: destinationDomain,
		IsHTTPS:           isHTTPS,
		CountdownSeconds:  h.config.InterstitialDelay,
		PriceMonthly:      h.config.SubscriptionMonthly,
		PriceYearly:       h.config.SubscriptionYearly,
		TelegramBotURL:    fmt.Sprintf("https://t.me/%s?start=subscribe", h.config.TelegramBotUsername),
	}

	if err := h.interstitial.Render(w, data); err != nil {
		h.logger.Error("Failed to render interstitial: %v", err)
		// Fallback to instant redirect on error
		http.Redirect(w, r, targetURL, http.StatusFound)
	}
}

// PublicShortenRequest represents public shorten request (no auth)
type PublicShortenRequest struct {
	URL string `json:"url"`
}

// PublicShortenResponse represents public shorten response
type PublicShortenResponse struct {
	ShortURL  string `json:"short_url"`
	ShortCode string `json:"short_code"`
}

// CreatePublicShortLink creates a short link without authentication using LinkService
// Rate limited to 5 requests per minute per IP
func (h *Handler) CreatePublicShortLink(w http.ResponseWriter, r *http.Request) {
	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	var req PublicShortenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Use LinkService with UserID=0 for anonymous links
	result, err := h.linkService.CreateLink(links.CreateLinkRequest{
		LongURL: req.URL,
		UserID:  0, // Anonymous
	})
	if err != nil {
		response.Error(w, err)
		return
	}

	resp := PublicShortenResponse{
		ShortURL:  result.ShortURL,
		ShortCode: result.ShortCode,
	}

	response.Created(w, resp)
}

// checkURLSafety checks URL safety using Google Safe Browsing API with caching
func (h *Handler) checkURLSafety(url string) (bool, string, error) {
	// 1. Check Redis cache first
	cached, err := h.redis.GetSafeBrowsingCache(url)
	if err == nil && cached != nil {
		h.logger.Info("Safe Browsing cache hit for %s", url)
		return cached.IsSafe, cached.Threat, nil
	}

	// 2. Query Safe Browsing API
	isSafe, threat, err := h.safeBrowsingClient.CheckURL(url)
	if err != nil {
		return false, "", err
	}

	// 3. Cache the result (24 hours TTL)
	if err := h.redis.SetSafeBrowsingCache(url, isSafe, threat); err != nil {
		h.logger.Error("Failed to cache Safe Browsing result: %v", err)
	}

	return isSafe, threat, nil
}

// renderBlockedPage renders a branded page for blocked links
func (h *Handler) renderBlockedPage(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)

	html := `<!DOCTYPE html>
<html lang="ru">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <meta name="robots" content="noindex, nofollow">
    <title>Ссылка заблокирована — Link19</title>
    <style>
        :root {
            --bg-primary: #0f172a;
            --bg-secondary: #1e293b;
            --accent: #f59e0b;
            --error: #ef4444;
            --text-primary: #f8fafc;
            --text-secondary: #94a3b8;
            --text-muted: #64748b;
            --border: rgba(148, 163, 184, 0.15);
        }
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Inter', sans-serif;
            background: var(--bg-primary);
            color: var(--text-primary);
            min-height: 100vh;
            display: flex;
            align-items: center;
            justify-content: center;
            padding: 20px;
            line-height: 1.5;
        }
        .container {
            max-width: 400px;
            width: 100%;
            text-align: center;
        }
        .logo {
            font-size: 24px;
            font-weight: 700;
            margin-bottom: 40px;
        }
        .logo span { color: var(--accent); }
        .icon-wrapper {
            width: 80px;
            height: 80px;
            background: rgba(239, 68, 68, 0.1);
            border-radius: 50%;
            display: flex;
            align-items: center;
            justify-content: center;
            margin: 0 auto 24px;
        }
        .icon-wrapper svg {
            width: 40px;
            height: 40px;
            color: var(--error);
        }
        h1 {
            font-size: 24px;
            font-weight: 700;
            margin-bottom: 12px;
            color: var(--error);
        }
        .message {
            color: var(--text-secondary);
            font-size: 16px;
            margin-bottom: 32px;
        }
        .info-box {
            background: var(--bg-secondary);
            border: 1px solid var(--border);
            border-radius: 12px;
            padding: 20px;
            margin-bottom: 24px;
            text-align: left;
        }
        .info-title {
            font-size: 14px;
            font-weight: 600;
            color: var(--text-secondary);
            margin-bottom: 8px;
        }
        .info-text {
            font-size: 13px;
            color: var(--text-muted);
        }
        .actions {
            display: flex;
            flex-direction: column;
            gap: 12px;
        }
        .btn {
            display: inline-flex;
            align-items: center;
            justify-content: center;
            gap: 8px;
            padding: 14px 24px;
            border-radius: 10px;
            font-size: 15px;
            font-weight: 600;
            text-decoration: none;
            transition: all 0.2s;
            cursor: pointer;
            border: none;
        }
        .btn-primary {
            background: var(--accent);
            color: #000;
        }
        .btn-primary:hover {
            background: #d97706;
            transform: translateY(-1px);
        }
        .btn-secondary {
            background: transparent;
            border: 1px solid var(--border);
            color: var(--text-secondary);
        }
        .btn-secondary:hover {
            border-color: var(--accent);
            color: var(--accent);
        }
        .footer {
            margin-top: 40px;
            font-size: 12px;
            color: var(--text-muted);
        }
        .footer a {
            color: var(--text-secondary);
            text-decoration: none;
        }
        .footer a:hover { color: var(--accent); }
        :focus-visible {
            outline: 2px solid var(--accent);
            outline-offset: 2px;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="logo">Link<span>19</span></div>

        <div class="icon-wrapper">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="10"/>
                <line x1="15" y1="9" x2="9" y2="15"/>
                <line x1="9" y1="9" x2="15" y2="15"/>
            </svg>
        </div>

        <h1>Ссылка заблокирована</h1>
        <p class="message">` + message + `</p>

        <div class="info-box">
            <div class="info-title">Почему это произошло?</div>
            <div class="info-text">
                Эта ссылка была заблокирована администрацией сервиса за нарушение правил использования или по запросу правообладателя.
            </div>
        </div>

        <div class="actions">
            <a href="https://t.me/link19_bot" class="btn btn-primary" target="_blank">
                <svg width="18" height="18" viewBox="0 0 24 24" fill="currentColor">
                    <path d="M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm4.64 6.8c-.15 1.58-.8 5.42-1.13 7.19-.14.75-.42 1-.68 1.03-.58.05-1.02-.38-1.58-.75-.88-.58-1.38-.94-2.23-1.5-.99-.65-.35-1.01.22-1.59.15-.15 2.71-2.48 2.76-2.69a.2.2 0 00-.05-.18c-.06-.05-.14-.03-.21-.02-.09.02-1.49.95-4.22 2.79-.4.27-.76.41-1.08.4-.36-.01-1.04-.2-1.55-.37-.63-.2-1.12-.31-1.08-.66.02-.18.27-.36.74-.55 2.92-1.27 4.86-2.11 5.83-2.51 2.78-1.16 3.35-1.36 3.73-1.36.08 0 .27.02.39.12.1.08.13.19.14.27-.01.06.01.24 0 .38z"/>
                </svg>
                Написать в поддержку
            </a>
            <a href="https://link19.ru" class="btn btn-secondary">
                На главную
            </a>
        </div>

        <div class="footer">
            <a href="https://link19.ru">link19.ru</a> — Короткие ссылки в Telegram
        </div>
    </div>
</body>
</html>`
	w.Write([]byte(html))
}

// renderQuarantinedPage renders warning page for quarantined links
func (h *Handler) renderQuarantinedPage(w http.ResponseWriter, r *http.Request, link *storage.Link) {
	// Extract domain from target URL
	targetDomain := link.LongURL
	if parsedURL, err := url.Parse(link.LongURL); err == nil {
		targetDomain = parsedURL.Host
		targetDomain = strings.TrimPrefix(targetDomain, "www.")
	}

	data := WarningData{
		ShortCode:      link.ShortCode,
		TargetURL:      link.LongURL,
		TargetDomain:   targetDomain,
		Reason:         WarningQuarantined,
		AllowProceed:   true, // Quarantined links allow "continue anyway"
		TelegramBotURL: fmt.Sprintf("https://t.me/%s", h.config.TelegramBotUsername),
		HomeURL:        h.baseURL,
	}

	// Add quarantine reason if available
	if link.QuarantineReason != "" {
		data.ReasonText = link.QuarantineReason
	}

	// Render with continue token (allows user to proceed)
	clientIP := getClientIPFromRequest(r)
	if err := h.warning.RenderWithContinue(w, data, clientIP); err != nil {
		h.logger.Error("Failed to render quarantine page: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// renderExpiredPage renders page for expired links
func (h *Handler) renderExpiredPage(w http.ResponseWriter, shortCode string) {
	data := WarningData{
		ShortCode:      shortCode,
		Reason:         WarningExpired,
		AllowProceed:   false,
		TelegramBotURL: fmt.Sprintf("https://t.me/%s", h.config.TelegramBotUsername),
		HomeURL:        h.baseURL,
	}

	if err := h.warning.Render(w, data); err != nil {
		h.logger.Error("Failed to render expired page: %v", err)
		http.Error(w, "This link has expired", http.StatusGone)
	}
}

// getClientIPFromRequest extracts client IP from request
func getClientIPFromRequest(r *http.Request) string {
	// Check X-Forwarded-For first (for reverse proxy)
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	// Check X-Real-IP
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}
	// Fall back to RemoteAddr
	ip := r.RemoteAddr
	if idx := strings.LastIndex(ip, ":"); idx != -1 {
		ip = ip[:idx]
	}
	return ip
}

// createSmartLinkEvent creates event when smartlink geo-rule triggers
func (h *Handler) createSmartLinkEvent(link *storage.Link, country, targetURL string) {
	// Determine which rule triggered
	ruleType := "geo"
	if country == "" || country == "Unknown" {
		ruleType = "platform"
	}

	dedupeKey := fmt.Sprintf("smartlink:%s:%s:%s", link.ShortCode, country, time.Now().Format("2006010215"))
	_ = h.postgres.CreateEvent(
		link.UserID,
		&link.ID,
		storage.EventTypeSmartLink,
		storage.EventSeverityInfo,
		fmt.Sprintf("SmartLink: переход на %s-версию", country),
		map[string]interface{}{
			"rule_type":  ruleType,
			"country":    country,
			"target_url": targetURL,
		},
		&dedupeKey,
	)
}
