package webapp

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"redirectpro/internal/apperror"
	"redirectpro/internal/config"
	"redirectpro/internal/links"
	"redirectpro/internal/middleware"
	"redirectpro/internal/plans"
	"redirectpro/internal/response"
	"redirectpro/internal/shortener"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

//go:embed static/*
var staticFiles embed.FS

// Handler handles WebApp requests
type Handler struct {
	postgres    *storage.PostgresDB
	redis       *storage.RedisClient
	config      *config.Config
	logger      *logger.Logger
	rateLimiter *middleware.RateLimiter
	validator   *shortener.Validator
	generator   *shortener.Generator
	linkService *links.Service
}

// NewHandler creates a new WebApp handler
func NewHandler(cfg *config.Config, postgres *storage.PostgresDB, redis *storage.RedisClient) *Handler {
	return &Handler{
		postgres:  postgres,
		redis:     redis,
		config:    cfg,
		logger:    logger.New("webapp"),
		validator: shortener.NewValidator(),
		generator: shortener.NewGenerator(),
	}
}

// SetLinkService sets the link service for unified link creation
func (h *Handler) SetLinkService(svc *links.Service) {
	h.linkService = svc
}

// SetRateLimiter sets the rate limiter for granular API limits
func (h *Handler) SetRateLimiter(rl *middleware.RateLimiter) {
	h.rateLimiter = rl
}

// RegisterRoutes registers WebApp routes
func (h *Handler) RegisterRoutes(r *mux.Router) {
	// Create webapp subrouter with security headers
	webapp := r.PathPrefix("/webapp").Subrouter()
	webapp.Use(h.securityHeadersMiddleware)

	// Serve static files
	staticFS, _ := fs.Sub(staticFiles, "static")
	webapp.PathPrefix("/static/").Handler(
		http.StripPrefix("/webapp/static/", http.FileServer(http.FS(staticFS))),
	)

	// Main app page
	webapp.HandleFunc("", h.handleIndex).Methods("GET")
	webapp.HandleFunc("/", h.handleIndex).Methods("GET")

	// Rate limit key function (by telegram_id or IP)
	keyFunc := func(r *http.Request) string {
		if userID := r.Context().Value("telegram_id"); userID != nil {
			return fmt.Sprintf("webapp:%d", userID.(int64))
		}
		return "webapp:" + middleware.GetClientIP(r)
	}

	// API endpoints (require auth + cache headers)
	api := webapp.PathPrefix("/api").Subrouter()
	api.Use(h.authMiddleware)
	api.Use(h.apiCacheMiddleware)

	// Granular rate limits per endpoint type
	if h.rateLimiter != nil {
		// Standard: 30 req/min (links, overview)
		standardLimit := h.rateLimiter.Middleware(middleware.RateLimitConfig{
			Limit: 30, Window: time.Minute, KeyFunc: keyFunc,
		})
		api.Handle("/links", standardLimit(http.HandlerFunc(h.handleGetLinks))).Methods("GET")
		api.Handle("/overview", standardLimit(http.HandlerFunc(h.handleGetOverview))).Methods("GET")

		// Heavy: 10 req/min (stats - database intensive)
		heavyLimit := h.rateLimiter.Middleware(middleware.RateLimitConfig{
			Limit: 10, Window: time.Minute, KeyFunc: keyFunc,
		})
		api.Handle("/links/{code}/stats", heavyLimit(http.HandlerFunc(h.handleGetLinkStats))).Methods("GET")
		api.Handle("/links/{code}/details", heavyLimit(http.HandlerFunc(h.handleGetLinkDetails))).Methods("GET")

		// Destructive: 10 req/min (delete, restore, create, update)
		destructiveLimit := h.rateLimiter.Middleware(middleware.RateLimitConfig{
			Limit: 10, Window: time.Minute, KeyFunc: keyFunc,
		})
		api.Handle("/links", destructiveLimit(http.HandlerFunc(h.handleCreateLink))).Methods("POST")
		api.Handle("/links/{code}", destructiveLimit(http.HandlerFunc(h.handleDeleteLink))).Methods("DELETE")
		api.Handle("/links/{code}", destructiveLimit(http.HandlerFunc(h.handleUpdateLink))).Methods("PATCH")
		api.Handle("/links/{code}/restore", destructiveLimit(http.HandlerFunc(h.handleRestoreLink))).Methods("POST")
	} else {
		// Fallback: no rate limiting
		api.HandleFunc("/links", h.handleGetLinks).Methods("GET")
		api.HandleFunc("/links", h.handleCreateLink).Methods("POST")
		api.HandleFunc("/links/{code}/stats", h.handleGetLinkStats).Methods("GET")
		api.HandleFunc("/links/{code}/details", h.handleGetLinkDetails).Methods("GET")
		api.HandleFunc("/links/{code}", h.handleDeleteLink).Methods("DELETE")
		api.HandleFunc("/links/{code}", h.handleUpdateLink).Methods("PATCH")
		api.HandleFunc("/links/{code}/restore", h.handleRestoreLink).Methods("POST")
		api.HandleFunc("/overview", h.handleGetOverview).Methods("GET")
	}

	// Events API (standard rate limit)
	api.HandleFunc("/events", h.handleGetEvents).Methods("GET")
	api.HandleFunc("/events/read", h.handleMarkEventsRead).Methods("POST")

	// Tags API
	api.HandleFunc("/tags", h.handleGetTags).Methods("GET")
	api.HandleFunc("/links/{code}/tags", h.handleSetTags).Methods("POST")

	// CSV Export
	api.HandleFunc("/export/links", h.handleExportLinks).Methods("GET")

	// Settings (Sprint 2.5)
	api.HandleFunc("/settings", h.handleGetSettings).Methods("GET")

	// Notification Settings
	api.HandleFunc("/settings/notifications", h.handleGetNotificationSettings).Methods("GET")
	api.HandleFunc("/settings/notifications", h.handleUpdateNotificationSettings).Methods("PUT")

	// Campaign Analytics API
	api.HandleFunc("/campaigns", h.handleGetCampaignsOverview).Methods("GET")
	api.HandleFunc("/links/{code}/campaigns", h.handleGetLinkCampaigns).Methods("GET")

	// UTM Templates API
	api.HandleFunc("/templates", h.handleGetTemplates).Methods("GET")
	api.HandleFunc("/templates", h.handleCreateTemplate).Methods("POST")
	api.HandleFunc("/templates/{id}", h.handleDeleteTemplate).Methods("DELETE")
	api.HandleFunc("/templates/generate", h.handleGenerateUTMUrl).Methods("POST")
}

// securityHeadersMiddleware adds CSP and security headers for WebApp
func (h *Handler) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// CSP for Telegram WebApp iframe with hardened directives
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' 'unsafe-inline' https://telegram.org https://cdn.jsdelivr.net; "+
				"style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data: https:; "+
				"connect-src 'self'; "+
				"font-src 'self'; "+
				"base-uri 'self'; "+
				"object-src 'none'; "+
				"frame-ancestors https://web.telegram.org https://t.me")

		// Additional security headers
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		next.ServeHTTP(w, r)
	})
}

// apiCacheMiddleware adds cache control headers for API endpoints
func (h *Handler) apiCacheMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent caching of sensitive API data
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		// Vary by auth header to prevent cache pollution
		w.Header().Set("Vary", "X-Telegram-Init-Data")

		next.ServeHTTP(w, r)
	})
}

// authMiddleware validates Telegram initData and ensures user exists
func (h *Handler) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Get initData from header
		initDataStr := r.Header.Get("X-Telegram-Init-Data")
		if initDataStr == "" {
			// Try query param
			initDataStr = r.URL.Query().Get("initData")
		}

		initData, err := ValidateInitData(initDataStr, h.config.TelegramBotToken, time.Hour)
		if err != nil {
			h.logger.Warn("WebApp auth failed: %v", err)
			response.Error(w, apperror.Unauthorized())
			return
		}

		// Ensure user exists in database (upsert)
		user := &storage.User{
			TelegramID:       initData.User.ID,
			Username:         initData.User.Username,
			SubscriptionType: "free",
		}
		h.postgres.CreateUser(user)

		// Store user ID in context
		ctx := context.WithValue(r.Context(), "telegram_id", initData.User.ID)
		ctx = context.WithValue(ctx, "telegram_user", initData.User)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// handleIndex serves the main WebApp page
func (h *Handler) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

// checkUserBlocked checks if user is blocked (full) and returns 403 if so
func (h *Handler) checkUserBlocked(w http.ResponseWriter, userID int64) bool {
	user, _ := h.postgres.GetUser(userID)
	if user != nil && user.IsBlocked && user.BlockType == "full" {
		response.Error(w, apperror.UserBlocked(user.BlockedReason))
		return true
	}
	return false
}

// LinkResponse represents a link in API response
type LinkResponse struct {
	ShortCode  string    `json:"short_code"`
	ShortURL   string    `json:"short_url"`
	LongURL    string    `json:"long_url"`
	Clicks     int64     `json:"clicks"`
	RawClicks  int64     `json:"raw_clicks"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	Status     string    `json:"status"`
	IsSmart    bool      `json:"is_smart"`
}

// LinksResponse represents paginated links response
type LinksResponse struct {
	Links  []LinkResponse `json:"links"`
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
}

// handleGetLinks returns user's links with pagination
func (h *Handler) handleGetLinks(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Parse query params
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	search := r.URL.Query().Get("search")
	sortBy := r.URL.Query().Get("sort")         // "clicks" or "created" (default)
	statusFilter := r.URL.Query().Get("status") // "active", "blocked", "expired"

	// Server-side search (AAA Polish) - pass search to database
	// Only fetch extra for status filter (search is now server-side)
	fetchLimit := limit
	fetchOffset := offset
	if statusFilter != "" {
		fetchLimit = 200 // fetch more to filter status in memory
		fetchOffset = 0
	}

	links, err := h.postgres.GetUserLinks(userID, fetchLimit, fetchOffset, search)
	if err != nil {
		h.logger.Error("Failed to get links: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Build response
	var responses []LinkResponse
	for _, link := range links {
		clicks, _ := h.redis.GetClickCount(link.ShortCode)
		rawClicks, _ := h.redis.GetRawClickCount(link.ShortCode)

		status := "active"
		if link.IsBlocked {
			status = "blocked"
		} else if link.IsExpired() {
			status = "expired"
		}

		// Filter by status if provided (computed status, not in DB)
		if statusFilter != "" && status != statusFilter {
			continue
		}

		// Note: Search filtering is now done server-side via ILIKE (AAA Polish)

		responses = append(responses, LinkResponse{
			ShortCode:  link.ShortCode,
			ShortURL:   h.config.GetBaseURL() + "/" + link.ShortCode,
			LongURL:    link.LongURL,
			Clicks:     clicks,
			RawClicks:  rawClicks,
			CreatedAt:  link.CreatedAt,
			ExpiresAt:  link.ExpiresAt,
			Status:     status,
			IsSmart:    link.SmartLinkConfig != nil,
		})
	}

	// Sort by clicks if requested (for top links)
	if sortBy == "clicks" {
		sort.Slice(responses, func(i, j int) bool {
			return responses[i].Clicks > responses[j].Clicks
		})
	}

	// Total is filtered count when filtering, otherwise from DB
	total := len(responses)
	if statusFilter == "" && search == "" {
		dbTotal, _ := h.postgres.CountUserLinks(userID)
		total = dbTotal
	}

	// Apply pagination after filtering
	start := offset
	if start > len(responses) {
		start = len(responses)
	}
	end := start + limit
	if end > len(responses) {
		end = len(responses)
	}
	paginatedLinks := responses[start:end]

	resp := LinksResponse{
		Links:  paginatedLinks,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}

	response.Success(w, resp)
}

// ========================================
// Create/Update Links API (Sprint 3)
// ========================================

// CreateLinkRequest represents a request to create a new link
type CreateLinkRequest struct {
	LongURL         string                   `json:"long_url"`
	SmartLinkConfig *storage.SmartLinkConfig `json:"smart_link_config,omitempty"`
}

// CreateLinkResponse represents the response after creating a link
type CreateLinkResponse struct {
	ShortCode string    `json:"short_code"`
	ShortURL  string    `json:"short_url"`
	LongURL   string    `json:"long_url"`
	CreatedAt time.Time `json:"created_at"`
}

// handleCreateLink creates a new short link using LinkService
func (h *Handler) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Parse request
	var req CreateLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Get user for premium checks
	user, _ := h.postgres.GetUser(userID)
	isFree := user == nil || user.IsFreeUser()

	// Check SmartLink (Premium only)
	if req.SmartLinkConfig != nil && isFree {
		response.Error(w, apperror.PremiumRequired("Smart Links доступны только в Premium"))
		return
	}

	// Check link limit for free users
	if isFree {
		linkCount, _ := h.postgres.CountUserLinks(userID)
		if linkCount >= h.config.FreeTierLinks {
			response.Error(w, apperror.LimitExceeded(linkCount, h.config.FreeTierLinks))
			return
		}
	}

	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	result, err := h.linkService.CreateLink(links.CreateLinkRequest{
		LongURL:         req.LongURL,
		UserID:          userID,
		SmartLinkConfig: req.SmartLinkConfig,
	})
	if err != nil {
		response.Error(w, err)
		return
	}

	resp := CreateLinkResponse{
		ShortCode: result.ShortCode,
		ShortURL:  result.ShortURL,
		LongURL:   result.LongURL,
		CreatedAt: result.CreatedAt,
	}

	response.Created(w, resp)
}

// UpdateLinkRequest represents a request to update a link
type UpdateLinkRequest struct {
	LongURL         *string                  `json:"long_url,omitempty"`
	SmartLinkConfig *storage.SmartLinkConfig `json:"smart_link_config,omitempty"`
}

// handleUpdateLink updates an existing link using LinkService
func (h *Handler) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Parse request
	var req UpdateLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Check SmartLink (Premium only)
	if req.SmartLinkConfig != nil {
		user, _ := h.postgres.GetUser(userID)
		if user == nil || user.IsFreeUser() {
			response.Error(w, apperror.PremiumRequired("Smart Links доступны только в Premium"))
			return
		}
	}

	// Use LinkService for update (includes Safe Browsing validation)
	err := h.linkService.UpdateLink(links.UpdateLinkRequest{
		ShortCode:       shortCode,
		UserID:          userID,
		LongURL:         req.LongURL,
		SmartLinkConfig: req.SmartLinkConfig,
	})
	if err != nil {
		response.Error(w, err)
		return
	}

	response.NoContent(w)
}

// StatsResponse represents link statistics
type StatsResponse struct {
	ShortCode        string          `json:"short_code"`
	LongURL          string          `json:"long_url"`
	TotalClicks      int64           `json:"total_clicks"`
	UniqueClicks     int64           `json:"unique_clicks"`
	QualityScore     int             `json:"quality_score"` // -1 means N/A (< 20 clicks)
	ClicksByDate     []DateCount     `json:"clicks_by_date"`
	ClicksByPlatform []PlatformCount `json:"clicks_by_platform"`
	ClicksByReferrer []ReferrerCount `json:"clicks_by_referrer"`
	ClicksByCountry  []CountryCount  `json:"clicks_by_country"`
	SmartLinkConfig  *storage.SmartLinkConfig `json:"smart_link_config,omitempty"`
}

type DateCount struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type PlatformCount struct {
	Platform string `json:"platform"`
	Count    int    `json:"count"`
}

type ReferrerCount struct {
	Referrer string `json:"referrer"`
	Count    int    `json:"count"`
}

type CountryCount struct {
	Country string `json:"country"`
	Count   int    `json:"count"`
}

// handleGetLinkStats returns detailed statistics for a link
func (h *Handler) handleGetLinkStats(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)
	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Check ownership
	isOwner, err := h.postgres.CheckLinkOwnership(shortCode, userID)
	if err != nil {
		h.logger.Error("CheckLinkOwnership error for %s: %v", shortCode, err)
		response.Error(w, apperror.LinkNotFound())
		return
	}
	if !isOwner {
		h.logger.Error("User %d does not own link %s", userID, shortCode)
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Get link stats
	stats, err := h.postgres.GetLinkStats(shortCode)
	if err != nil {
		h.logger.Error("GetLinkStats error for %s: %v", shortCode, err)
		response.Error(w, apperror.LinkNotFound())
		return
	}
	if stats == nil {
		h.logger.Error("GetLinkStats returned nil for %s", shortCode)
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Get raw clicks from Redis
	rawClicks, _ := h.redis.GetRawClickCount(shortCode)
	uniqueClicks := int64(stats.TotalClicks)

	// Calculate quality score (unique/total ratio * 100)
	// Return -1 (N/A) when clicks < 20 to avoid noisy metrics
	qualityScore := -1
	if rawClicks >= 20 {
		qualityScore = int((float64(uniqueClicks) / float64(rawClicks)) * 100)
		if qualityScore > 100 {
			qualityScore = 100
		}
	}

	// Build response
	resp := StatsResponse{
		ShortCode:    stats.ShortCode,
		LongURL:      stats.LongURL,
		TotalClicks:  rawClicks,
		UniqueClicks: uniqueClicks,
		QualityScore: qualityScore,
	}

	// Format clicks by date
	for _, cbd := range stats.ClicksByDate {
		resp.ClicksByDate = append(resp.ClicksByDate, DateCount{
			Date:  cbd.Date.Format("2006-01-02"),
			Count: cbd.Count,
		})
	}

	// Format clicks by platform
	for _, cbp := range stats.ClicksByPlatform {
		resp.ClicksByPlatform = append(resp.ClicksByPlatform, PlatformCount{
			Platform: cbp.Platform,
			Count:    cbp.Count,
		})
	}

	// Get referrer stats (from database)
	referrerStats, _ := h.postgres.GetClicksByReferrer(shortCode)
	for _, cbr := range referrerStats {
		resp.ClicksByReferrer = append(resp.ClicksByReferrer, ReferrerCount{
			Referrer: cbr.Referrer,
			Count:    cbr.Count,
		})
	}

	// Get country stats (from database)
	countryStats, _ := h.postgres.GetClicksByCountry(shortCode)
	for _, cbc := range countryStats {
		resp.ClicksByCountry = append(resp.ClicksByCountry, CountryCount{
			Country: cbc.Country,
			Count:   cbc.Count,
		})
	}

	// Get SmartLinkConfig
	link, _ := h.postgres.GetLink(shortCode)
	if link != nil {
		resp.SmartLinkConfig = link.SmartLinkConfig
	}

	response.Success(w, resp)
}

// ========================================
// Combined Link Details Endpoint (AAA Polish)
// ========================================

// CampaignStatsEmbedded represents campaign stats embedded in LinkDetailsResponse
type CampaignStatsEmbedded struct {
	TotalClicks int                         `json:"total_clicks"`
	ByCampaign  []storage.CampaignBreakdown `json:"by_campaign"`
	BySource    []storage.CampaignBreakdown `json:"by_source"`
	ByMedium    []storage.CampaignBreakdown `json:"by_medium"`
}

// LinkDetailsResponse combines all link data in a single response
type LinkDetailsResponse struct {
	// Basic info
	ShortCode string     `json:"short_code"`
	ShortURL  string     `json:"short_url"`
	LongURL   string     `json:"long_url"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Status    string     `json:"status"`

	// Stats
	TotalClicks      int64           `json:"total_clicks"`
	UniqueClicks     int64           `json:"unique_clicks"`
	QualityScore     int             `json:"quality_score"`
	ClicksByDate     []DateCount     `json:"clicks_by_date"`
	ClicksByPlatform []PlatformCount `json:"clicks_by_platform"`
	ClicksByReferrer []ReferrerCount `json:"clicks_by_referrer"`
	ClicksByCountry  []CountryCount  `json:"clicks_by_country"`

	// Campaigns
	Campaigns *CampaignStatsEmbedded `json:"campaigns,omitempty"`

	// Smart Link
	SmartLinkConfig *storage.SmartLinkConfig `json:"smart_link_config,omitempty"`

	// UTM Templates (system + user)
	UTMTemplates []storage.UTMTemplate `json:"utm_templates"`
}

// handleGetLinkDetails returns all link data in a single request (AAA polish)
func (h *Handler) handleGetLinkDetails(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)
	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Check ownership
	isOwner, err := h.postgres.CheckLinkOwnership(shortCode, userID)
	if err != nil || !isOwner {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Get link basic info
	link, err := h.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Get link stats
	stats, err := h.postgres.GetLinkStats(shortCode)
	if err != nil {
		h.logger.Error("GetLinkStats error for %s: %v", shortCode, err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Get raw clicks from Redis
	rawClicks, _ := h.redis.GetRawClickCount(shortCode)
	uniqueClicks := int64(stats.TotalClicks)

	// Calculate quality score
	qualityScore := -1
	if rawClicks >= 20 {
		qualityScore = int((float64(uniqueClicks) / float64(rawClicks)) * 100)
		if qualityScore > 100 {
			qualityScore = 100
		}
	}

	// Determine status
	status := "active"
	if link.IsBlocked {
		status = "blocked"
	} else if link.IsDeleted {
		status = "deleted"
	} else if link.ExpiresAt != nil && link.ExpiresAt.Before(time.Now()) {
		status = "expired"
	}

	// Build response
	resp := LinkDetailsResponse{
		ShortCode:    shortCode,
		ShortURL:     h.config.GetBaseURL() + "/" + shortCode,
		LongURL:      link.LongURL,
		CreatedAt:    link.CreatedAt,
		ExpiresAt:    link.ExpiresAt,
		Status:       status,
		TotalClicks:  rawClicks,
		UniqueClicks: uniqueClicks,
		QualityScore: qualityScore,
	}

	// Format clicks by date
	for _, cbd := range stats.ClicksByDate {
		resp.ClicksByDate = append(resp.ClicksByDate, DateCount{
			Date:  cbd.Date.Format("2006-01-02"),
			Count: cbd.Count,
		})
	}

	// Format clicks by platform
	for _, cbp := range stats.ClicksByPlatform {
		resp.ClicksByPlatform = append(resp.ClicksByPlatform, PlatformCount{
			Platform: cbp.Platform,
			Count:    cbp.Count,
		})
	}

	// Get referrer stats
	referrerStats, _ := h.postgres.GetClicksByReferrer(shortCode)
	for _, cbr := range referrerStats {
		resp.ClicksByReferrer = append(resp.ClicksByReferrer, ReferrerCount{
			Referrer: cbr.Referrer,
			Count:    cbr.Count,
		})
	}

	// Get country stats
	countryStats, _ := h.postgres.GetClicksByCountry(shortCode)
	for _, cbc := range countryStats {
		resp.ClicksByCountry = append(resp.ClicksByCountry, CountryCount{
			Country: cbc.Country,
			Count:   cbc.Count,
		})
	}

	// Smart Link config
	resp.SmartLinkConfig = link.SmartLinkConfig

	// Get campaign stats
	campaignStats, err := h.postgres.GetCampaignStats(shortCode)
	if err == nil && campaignStats != nil && campaignStats.TotalClicks > 0 {
		resp.Campaigns = &CampaignStatsEmbedded{
			TotalClicks: campaignStats.TotalClicks,
			ByCampaign:  campaignStats.ByCampaign,
			BySource:    campaignStats.BySource,
			ByMedium:    campaignStats.ByMedium,
		}
	}

	// Get UTM templates (system + user)
	userTemplates, _ := h.postgres.GetUserUTMTemplates(userID)
	allTemplates := make([]storage.UTMTemplate, 0, len(systemTemplates)+len(userTemplates))
	allTemplates = append(allTemplates, systemTemplates...)
	allTemplates = append(allTemplates, userTemplates...)
	resp.UTMTemplates = allTemplates

	response.Success(w, resp)
}

// handleDeleteLink soft-deletes a user's link using LinkService
func (h *Handler) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	vars := mux.Vars(r)
	shortCode := vars["code"]

	err := h.linkService.SoftDeleteLink(shortCode, userID)
	if err != nil {
		response.Error(w, err)
		return
	}

	response.NoContent(w)
}

// handleRestoreLink restores a soft-deleted link using LinkService
func (h *Handler) handleRestoreLink(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// LinkService is required
	if h.linkService == nil {
		h.logger.Error("LinkService not configured")
		response.Error(w, apperror.Internal(nil))
		return
	}

	vars := mux.Vars(r)
	shortCode := vars["code"]

	err := h.linkService.RestoreLink(shortCode, userID)
	if err != nil {
		response.Error(w, err)
		return
	}

	response.NoContent(w)
}

// OverviewResponse represents user's overview statistics
type OverviewResponse struct {
	TotalLinks   int              `json:"total_links"`
	TotalClicks  int              `json:"total_clicks"`
	ClicksToday  int              `json:"clicks_today"`
	ClicksWeek   int              `json:"clicks_week"`
	Period       string           `json:"period"`        // today, week, month (UTC)
	UnreadEvents int              `json:"unread_events"` // unread event count
	Subscription SubscriptionInfo `json:"subscription"`
	TopLink      *TopLinkInfo     `json:"top_link,omitempty"`
}

type SubscriptionInfo struct {
	Type      string     `json:"type"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type TopLinkInfo struct {
	ShortCode string `json:"short_code"`
	Clicks    int    `json:"clicks"`
}

// handleGetOverview returns user's aggregated statistics
func (h *Handler) handleGetOverview(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Parse period param (today, week, month)
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "week"
	}

	// Get user stats
	stats, err := h.postgres.GetUserStats(userID)
	if err != nil {
		h.logger.Error("Failed to get user stats: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Get user for subscription info
	user, _ := h.postgres.GetUser(userID)

	resp := OverviewResponse{
		TotalLinks:  stats.TotalLinks,
		TotalClicks: stats.TotalClicks,
		Period:      period,
	}

	// Subscription info
	if user != nil {
		resp.Subscription.Type = user.SubscriptionType
		if user.IsSubscribed() {
			resp.Subscription.ExpiresAt = user.SubscriptionUntil
		}
	} else {
		resp.Subscription.Type = "free"
	}

	// Get unread event count
	unreadCount, _ := h.postgres.GetUnreadEventCount(userID)
	resp.UnreadEvents = unreadCount

	response.Success(w, resp)
}

// ========================================
// Events API (Sprint 1)
// ========================================

// EventAction represents an action button for an event
type EventAction struct {
	Label  string `json:"label"`
	Action string `json:"action"` // "stats", "sources", "export", "appeal", etc.
	URL    string `json:"url,omitempty"`
}

// EventResponse represents an event in API response
type EventResponse struct {
	ID        int64                  `json:"id"`
	EventType string                 `json:"event_type"`
	Severity  int                    `json:"severity"`
	Title     string                 `json:"title"`
	ShortCode string                 `json:"short_code,omitempty"`
	Data      map[string]interface{} `json:"data,omitempty"`
	CreatedAt time.Time              `json:"created_at"`
	IsRead    bool                   `json:"is_read"`
	Actions   []EventAction          `json:"actions,omitempty"`
}

// getEventActions returns action buttons for an event type
func getEventActions(eventType string, shortCode string) []EventAction {
	if shortCode == "" {
		return nil
	}

	switch eventType {
	case storage.EventTypeSpike:
		return []EventAction{
			{Label: "Источники", Action: "sources", URL: "#link/" + shortCode},
			{Label: "Экспорт", Action: "export"},
		}
	case storage.EventTypeSecurity:
		return []EventAction{
			{Label: "Причина", Action: "reason"},
			{Label: "Апелляция", Action: "appeal"},
		}
	case storage.EventTypeMilestone, storage.EventTypeFirstClick:
		return []EventAction{
			{Label: "Статистика", Action: "stats", URL: "#link/" + shortCode},
		}
	case storage.EventTypeExpiring:
		return []EventAction{
			{Label: "Продлить", Action: "extend"},
			{Label: "Удалить", Action: "delete"},
		}
	case storage.EventTypeGeoNew:
		return []EventAction{
			{Label: "География", Action: "geo", URL: "#link/" + shortCode},
		}
	case storage.EventTypeRefNew:
		return []EventAction{
			{Label: "Источники", Action: "sources", URL: "#link/" + shortCode},
		}
	default:
		return nil
	}
}

// EventsResponse represents paginated events response
type EventsResponse struct {
	Events      []EventResponse `json:"events"`
	UnreadCount int             `json:"unread_count"`
	NextCursor  string          `json:"next_cursor,omitempty"`
}

// handleGetEvents returns user's events with cursor pagination
// Events are filtered by user's notification settings
func (h *Handler) handleGetEvents(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Parse query params
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	cursor := r.URL.Query().Get("cursor")

	// Get notification settings for filtering
	settings, err := h.postgres.GetNotificationSettings(userID)
	if err != nil {
		h.logger.Error("Failed to get notification settings: %v", err)
		// Continue without filtering on error
	}

	// Get events from database (fetch more than needed for filtering)
	fetchLimit := limit * 3 // Fetch extra to account for filtered events
	if fetchLimit > 100 {
		fetchLimit = 100
	}
	events, nextCursor, unreadCount, err := h.postgres.GetUserEvents(userID, fetchLimit, cursor)
	if err != nil {
		h.logger.Error("Failed to get events: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Build response, filtering by enabled event types
	var responses []EventResponse
	for _, e := range events {
		// Filter by notification settings if available
		if settings != nil && settings.Events != nil {
			if enabled, ok := settings.Events[e.EventType]; ok && !enabled {
				// Event type is disabled - skip it
				continue
			}
		}

		responses = append(responses, EventResponse{
			ID:        e.ID,
			EventType: e.EventType,
			Severity:  e.Severity,
			Title:     e.Title,
			ShortCode: e.ShortCode,
			Data:      e.Data,
			CreatedAt: e.CreatedAt,
			IsRead:    e.IsRead,
			Actions:   getEventActions(e.EventType, e.ShortCode),
		})

		// Stop when we have enough
		if len(responses) >= limit {
			break
		}
	}

	resp := EventsResponse{
		Events:      responses,
		UnreadCount: unreadCount,
		NextCursor:  nextCursor,
	}

	response.Success(w, resp)
}

// handleMarkEventsRead marks all events as read
func (h *Handler) handleMarkEventsRead(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	err := h.postgres.MarkEventsRead(userID)
	if err != nil {
		h.logger.Error("Failed to mark events read: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	response.NoContent(w)
}

// ========================================
// Tags API (Sprint 1)
// ========================================

// TagsResponse represents user's tags
type TagsResponse struct {
	Tags []TagInfo `json:"tags"`
}

type TagInfo struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// handleGetTags returns user's tags with counts
func (h *Handler) handleGetTags(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	tags, err := h.postgres.GetUserTags(userID)
	if err != nil {
		h.logger.Error("Failed to get tags: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	var tagInfos []TagInfo
	for _, t := range tags {
		tagInfos = append(tagInfos, TagInfo{
			Tag:   t.Tag,
			Count: t.Count,
		})
	}

	resp := TagsResponse{Tags: tagInfos}
	response.Success(w, resp)
}

// SetTagsRequest represents request to set tags on a link
type SetTagsRequest struct {
	Tags []string `json:"tags"`
}

// handleSetTags sets tags on a link (idempotent)
func (h *Handler) handleSetTags(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)
	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Check ownership
	isOwner, err := h.postgres.CheckLinkOwnership(shortCode, userID)
	if err != nil || !isOwner {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Parse request
	var req SetTagsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Validate tags (2-30 chars, a-z0-9-_ only)
	validTags := make([]string, 0, len(req.Tags))
	for _, tag := range req.Tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if len(tag) < 2 || len(tag) > 30 {
			continue
		}
		if !isValidTag(tag) {
			continue
		}
		validTags = append(validTags, tag)
		if len(validTags) >= 10 { // max 10 tags per link
			break
		}
	}

	// Get link ID
	link, err := h.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Set tags
	err = h.postgres.SetLinkTags(link.ID, validTags)
	if err != nil {
		h.logger.Error("Failed to set tags: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Ensure tags exist in user's palette
	for _, tag := range validTags {
		h.postgres.EnsureUserTag(userID, tag, "#f59e0b")
	}

	response.Success(w, map[string][]string{"tags": validTags})
}

// isValidTag checks if tag contains only valid characters
func isValidTag(tag string) bool {
	for _, c := range tag {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ========================================
// CSV Export (Sprint 1)
// ========================================

// handleExportLinks exports user's links as CSV (Premium only)
func (h *Handler) handleExportLinks(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Check Premium subscription
	user, err := h.postgres.GetUser(userID)
	if err != nil || user == nil || user.IsFreeUser() {
		response.Error(w, apperror.PremiumRequired("Экспорт данных доступен только в Premium"))
		return
	}

	// Parse query params
	tag := r.URL.Query().Get("tag")

	// Get all links (up to 50k)
	links, allTags, _, err := h.postgres.GetUserLinksWithTags(userID, 50000, "", tag)
	if err != nil {
		h.logger.Error("Failed to get links for export: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Set CSV headers
	filename := fmt.Sprintf("link19-links-%s.csv", time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))

	// Write BOM for Excel compatibility
	w.Write([]byte{0xEF, 0xBB, 0xBF})

	// Write header
	w.Write([]byte("short_code,short_url,long_url,clicks,unique_clicks,created_at,tags\n"))

	// Write rows
	for i, link := range links {
		clicks, _ := h.redis.GetRawClickCount(link.ShortCode)
		uniqueClicks, _ := h.redis.GetClickCount(link.ShortCode)

		// Format tags as semicolon-separated
		tagStr := strings.Join(allTags[i], ";")

		// Escape CSV fields
		shortURL := h.config.GetBaseURL() + "/" + link.ShortCode
		longURLEscaped := escapeCSV(link.LongURL)
		tagsEscaped := escapeCSV(tagStr)

		row := fmt.Sprintf("%s,%s,%s,%d,%d,%s,%s\n",
			link.ShortCode,
			shortURL,
			longURLEscaped,
			clicks,
			uniqueClicks,
			link.CreatedAt.Format("2006-01-02"),
			tagsEscaped,
		)
		w.Write([]byte(row))
	}
}

// escapeCSV escapes a string for CSV (handles quotes, commas, newlines)
func escapeCSV(s string) string {
	needsQuotes := strings.ContainsAny(s, ",\"\r\n")
	if !needsQuotes {
		return s
	}
	// Escape double quotes by doubling them
	escaped := strings.ReplaceAll(s, "\"", "\"\"")
	return "\"" + escaped + "\""
}

// UsageInfo represents current usage statistics
type UsageInfo struct {
	LinksUsed    int     `json:"links_used"`
	LinksLimit   int     `json:"links_limit"`
	UsagePercent float64 `json:"usage_percent"`
}

// SettingsResponse represents user settings and limits
type SettingsResponse struct {
	Subscription string           `json:"subscription"`
	ExpiresAt    *time.Time       `json:"expires_at,omitempty"`
	Usage        UsageInfo        `json:"usage"`
	Limits       plans.PlanLimits `json:"limits"`
}

// handleGetSettings returns user settings and limits
func (h *Handler) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Get user info
	user, err := h.postgres.GetUser(userID)
	if err != nil {
		h.logger.Error("Failed to get user for settings: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Count user links
	linksUsed, _ := h.postgres.CountUserLinks(userID)

	// Determine plan type using plans package (source of truth)
	var planType plans.PlanType
	var expiresAt *time.Time
	if user != nil {
		planType = plans.GetUserPlanType(user.SubscriptionType, user.SubscriptionUntil)
		if user.SubscriptionUntil != nil && user.SubscriptionUntil.After(time.Now()) {
			expiresAt = user.SubscriptionUntil
		}
	} else {
		planType = plans.Free
	}
	limits := plans.GetLimits(planType)

	// Calculate usage percentage
	usagePercent := float64(0)
	if limits.Links > 0 {
		usagePercent = float64(linksUsed) / float64(limits.Links) * 100
	}

	resp := SettingsResponse{
		Subscription: string(planType),
		ExpiresAt:    expiresAt,
		Usage: UsageInfo{
			LinksUsed:    int(linksUsed),
			LinksLimit:   limits.Links,
			UsagePercent: usagePercent,
		},
		Limits: limits,
	}

	response.Success(w, resp)
}

// NotificationSettingsResponse for GET /settings/notifications
type NotificationSettingsResponse struct {
	Settings *storage.NotificationSettings `json:"settings"`
	Tags     []storage.TagCount            `json:"tags"` // for tag filter dropdown
}

// handleGetNotificationSettings returns user notification preferences
func (h *Handler) handleGetNotificationSettings(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	settings, err := h.postgres.GetNotificationSettings(userID)
	if err != nil {
		h.logger.Error("Failed to get notification settings: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	// Get user tags for filter dropdown
	tags, err := h.postgres.GetUserTags(userID)
	if err != nil {
		h.logger.Error("Failed to get user tags: %v", err)
		// Non-fatal, continue with empty tags
		tags = []storage.TagCount{}
	}

	response.Success(w, NotificationSettingsResponse{
		Settings: settings,
		Tags:     tags,
	})
}

// handleUpdateNotificationSettings updates user notification preferences
func (h *Handler) handleUpdateNotificationSettings(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	var settings storage.NotificationSettings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Validate settings
	if settings.Events == nil {
		settings.Events = make(map[string]bool)
	}

	if err := h.postgres.UpdateNotificationSettings(userID, &settings); err != nil {
		h.logger.Error("Failed to update notification settings: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	response.Success(w, settings)
}

// ========================================
// Campaign Analytics API (UTM Tracking)
// ========================================

// System UTM templates (hardcoded)
var systemTemplates = []storage.UTMTemplate{
	{ID: "sys-telegram-post", Name: "Telegram Post", UTMSource: "telegram", UTMMedium: "social", UTMCampaign: "post", IsSystem: true},
	{ID: "sys-telegram-bio", Name: "Telegram Bio", UTMSource: "telegram", UTMMedium: "bio", UTMCampaign: "profile", IsSystem: true},
	{ID: "sys-tiktok-bio", Name: "TikTok Bio", UTMSource: "tiktok", UTMMedium: "bio", UTMCampaign: "profile", IsSystem: true},
	{ID: "sys-instagram-story", Name: "Instagram Story", UTMSource: "instagram", UTMMedium: "story", UTMCampaign: "story", IsSystem: true},
	{ID: "sys-instagram-bio", Name: "Instagram Bio", UTMSource: "instagram", UTMMedium: "bio", UTMCampaign: "profile", IsSystem: true},
	{ID: "sys-youtube-desc", Name: "YouTube Description", UTMSource: "youtube", UTMMedium: "description", UTMCampaign: "video", IsSystem: true},
	{ID: "sys-email-newsletter", Name: "Email Newsletter", UTMSource: "email", UTMMedium: "newsletter", UTMCampaign: "campaign", IsSystem: true},
	{ID: "sys-qr-code", Name: "QR Code", UTMSource: "qr", UTMMedium: "offline", UTMCampaign: "print", IsSystem: true},
}

// CampaignsOverviewResponse represents user campaign overview
type CampaignsOverviewResponse struct {
	TotalClicks  int                       `json:"total_clicks"`
	TopCampaigns []storage.CampaignBreakdown `json:"top_campaigns"`
	TopSources   []storage.CampaignBreakdown `json:"top_sources"`
	TopMediums   []storage.CampaignBreakdown `json:"top_mediums"`
}

// handleGetCampaignsOverview returns user's campaign analytics overview
func (h *Handler) handleGetCampaignsOverview(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	overview, err := h.postgres.GetUserCampaignOverview(userID)
	if err != nil {
		h.logger.Error("Failed to get campaign overview: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	if overview == nil {
		overview = &storage.UserCampaignOverview{
			TotalClicks:  0,
			TopCampaigns: []storage.CampaignBreakdown{},
			TopSources:   []storage.CampaignBreakdown{},
			TopMediums:   []storage.CampaignBreakdown{},
		}
	}

	response.Success(w, CampaignsOverviewResponse{
		TotalClicks:  overview.TotalClicks,
		TopCampaigns: overview.TopCampaigns,
		TopSources:   overview.TopSources,
		TopMediums:   overview.TopMediums,
	})
}

// LinkCampaignsResponse represents campaign stats for a specific link
type LinkCampaignsResponse struct {
	ShortCode   string                      `json:"short_code"`
	TotalClicks int                         `json:"total_clicks"`
	ByCampaign  []storage.CampaignBreakdown `json:"by_campaign"`
	BySource    []storage.CampaignBreakdown `json:"by_source"`
	ByMedium    []storage.CampaignBreakdown `json:"by_medium"`
}

// handleGetLinkCampaigns returns campaign stats for a specific link
func (h *Handler) handleGetLinkCampaigns(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)
	vars := mux.Vars(r)
	shortCode := vars["code"]

	// Check ownership
	isOwner, err := h.postgres.CheckLinkOwnership(shortCode, userID)
	if err != nil || !isOwner {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	stats, err := h.postgres.GetCampaignStats(shortCode)
	if err != nil {
		h.logger.Error("Failed to get campaign stats for %s: %v", shortCode, err)
		response.Error(w, apperror.Internal(err))
		return
	}

	if stats == nil {
		stats = &storage.CampaignStats{
			TotalClicks: 0,
			ByCampaign:  []storage.CampaignBreakdown{},
			BySource:    []storage.CampaignBreakdown{},
			ByMedium:    []storage.CampaignBreakdown{},
		}
	}

	response.Success(w, LinkCampaignsResponse{
		ShortCode:   shortCode,
		TotalClicks: stats.TotalClicks,
		ByCampaign:  stats.ByCampaign,
		BySource:    stats.BySource,
		ByMedium:    stats.ByMedium,
	})
}

// ========================================
// UTM Templates API
// ========================================

// TemplatesResponse represents list of UTM templates
type TemplatesResponse struct {
	Templates []storage.UTMTemplate `json:"templates"`
}

// handleGetTemplates returns system + user UTM templates
func (h *Handler) handleGetTemplates(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Get user templates
	userTemplates, err := h.postgres.GetUserUTMTemplates(userID)
	if err != nil {
		h.logger.Error("Failed to get user templates: %v", err)
		// Non-fatal, continue with empty list
		userTemplates = []storage.UTMTemplate{}
	}

	// Combine system + user templates
	allTemplates := make([]storage.UTMTemplate, 0, len(systemTemplates)+len(userTemplates))
	allTemplates = append(allTemplates, systemTemplates...)
	allTemplates = append(allTemplates, userTemplates...)

	response.Success(w, TemplatesResponse{Templates: allTemplates})
}

// CreateTemplateRequest represents request to create UTM template
type CreateTemplateRequest struct {
	Name        string `json:"name"`
	UTMSource   string `json:"utm_source"`
	UTMMedium   string `json:"utm_medium"`
	UTMCampaign string `json:"utm_campaign"`
	UTMContent  string `json:"utm_content,omitempty"`
	UTMTerm     string `json:"utm_term,omitempty"`
}

// handleCreateTemplate creates a new user UTM template (Premium only)
func (h *Handler) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	// Check Premium subscription
	user, err := h.postgres.GetUser(userID)
	if err != nil || user == nil || user.IsFreeUser() {
		response.Error(w, apperror.PremiumRequired("UTM шаблоны доступны только в Premium"))
		return
	}

	var req CreateTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Validate
	if req.Name == "" {
		response.Error(w, apperror.InvalidRequest("название шаблона обязательно"))
		return
	}
	if len(req.Name) > 100 {
		response.Error(w, apperror.InvalidRequest("название слишком длинное"))
		return
	}

	template := &storage.UTMTemplate{
		UserID:      userID,
		Name:        req.Name,
		UTMSource:   truncateStr(req.UTMSource, 100),
		UTMMedium:   truncateStr(req.UTMMedium, 100),
		UTMCampaign: truncateStr(req.UTMCampaign, 100),
		UTMContent:  truncateStr(req.UTMContent, 100),
		UTMTerm:     truncateStr(req.UTMTerm, 100),
	}

	if err := h.postgres.CreateUTMTemplate(template); err != nil {
		h.logger.Error("Failed to create template: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	response.Created(w, template)
}

// handleDeleteTemplate deletes a user UTM template
func (h *Handler) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)
	vars := mux.Vars(r)
	templateID := vars["id"]

	// Prevent deletion of system templates
	if strings.HasPrefix(templateID, "sys-") {
		response.Error(w, apperror.InvalidRequest("системные шаблоны нельзя удалить"))
		return
	}

	if err := h.postgres.DeleteUTMTemplate(templateID, userID); err != nil {
		h.logger.Error("Failed to delete template: %v", err)
		response.Error(w, apperror.Internal(err))
		return
	}

	response.NoContent(w)
}

// GenerateUTMRequest represents request to generate URL with UTM params
type GenerateUTMRequest struct {
	ShortCode   string `json:"short_code"`
	UTMSource   string `json:"utm_source"`
	UTMMedium   string `json:"utm_medium"`
	UTMCampaign string `json:"utm_campaign"`
	UTMContent  string `json:"utm_content,omitempty"`
	UTMTerm     string `json:"utm_term,omitempty"`
}

// GenerateUTMResponse represents generated URL with UTM params
type GenerateUTMResponse struct {
	URL string `json:"url"`
}

// handleGenerateUTMUrl generates a short URL with UTM parameters
func (h *Handler) handleGenerateUTMUrl(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value("telegram_id").(int64)

	var req GenerateUTMRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.Error(w, apperror.InvalidRequest("неверный формат запроса"))
		return
	}

	// Validate short code ownership
	isOwner, err := h.postgres.CheckLinkOwnership(req.ShortCode, userID)
	if err != nil || !isOwner {
		response.Error(w, apperror.LinkNotFound())
		return
	}

	// Build URL with UTM params
	baseURL := h.config.GetBaseURL() + "/" + req.ShortCode
	params := url.Values{}
	if req.UTMSource != "" {
		params.Set("utm_source", req.UTMSource)
	}
	if req.UTMMedium != "" {
		params.Set("utm_medium", req.UTMMedium)
	}
	if req.UTMCampaign != "" {
		params.Set("utm_campaign", req.UTMCampaign)
	}
	if req.UTMContent != "" {
		params.Set("utm_content", req.UTMContent)
	}
	if req.UTMTerm != "" {
		params.Set("utm_term", req.UTMTerm)
	}

	fullURL := baseURL
	if len(params) > 0 {
		fullURL += "?" + params.Encode()
	}

	response.Success(w, GenerateUTMResponse{URL: fullURL})
}

// truncateStr truncates string to max length
func truncateStr(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}
