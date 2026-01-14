package admin

import (
	"bytes"
	"context"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"redirectpro/internal/abuse"
	"redirectpro/internal/config"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

//go:embed admin.html
var adminHTML embed.FS

const sessionCookieName = "admin_session"
const sessionDuration = 24 * time.Hour

// Handler handles admin panel requests
type Handler struct {
	db          *storage.PostgresDB
	cfg         *config.Config
	log         *logger.Logger
	template    *template.Template
	pipeline    *abuse.Pipeline  // abuse pipeline for status and force update
	auditLogger *AuditLogger     // audit logging
}

// NewHandler creates a new admin handler
func NewHandler(db *storage.PostgresDB, cfg *config.Config, log *logger.Logger, pipeline *abuse.Pipeline) (*Handler, error) {
	tmpl, err := template.ParseFS(adminHTML, "admin.html")
	if err != nil {
		return nil, fmt.Errorf("failed to parse admin template: %w", err)
	}

	return &Handler{
		db:          db,
		cfg:         cfg,
		log:         log,
		template:    tmpl,
		pipeline:    pipeline,
		auditLogger: NewAuditLogger(db, log),
	}, nil
}

// AuthMiddleware checks admin authentication
func (h *Handler) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Allow login endpoints without auth
		if r.URL.Path == "/admin/login" || r.URL.Path == "/admin/login/2fa" {
			next.ServeHTTP(w, r)
			return
		}

		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			h.handleUnauthenticated(w, r)
			return
		}

		// Check session in database
		session, err := h.db.GetAdminSession(cookie.Value)
		if err != nil || session == nil {
			h.handleUnauthenticated(w, r)
			return
		}

		// Check if session is expired
		if time.Now().After(session.ExpiresAt) {
			h.db.DeleteAdminSession(cookie.Value)
			h.handleUnauthenticated(w, r)
			return
		}

		// Get admin user
		admin, err := h.db.GetAdminByID(session.AdminID)
		if err != nil || admin == nil || !admin.IsActive {
			h.db.DeleteAdminSession(cookie.Value)
			h.handleUnauthenticated(w, r)
			return
		}

		// Check if 2FA is required but not verified
		if admin.TOTPEnabled && !session.Is2FAVerified {
			// Redirect to 2FA verification
			if strings.HasPrefix(r.URL.Path, "/admin/api/") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error":       "2FA verification required",
					"require_2fa": true,
				})
				return
			}
			http.Redirect(w, r, "/admin/login?2fa=1", http.StatusSeeOther)
			return
		}

		// Update last activity
		h.db.UpdateSessionActivity(session.ID)

		// Convert storage.AuthenticatedAdmin to admin.AuthenticatedAdmin and add to context
		adminUser := &AuthenticatedAdmin{
			ID:            admin.ID,
			Username:      admin.Username,
			PasswordHash:  admin.PasswordHash,
			Email:         admin.Email.String,
			Role:          Role(admin.Role),
			IsActive:      admin.IsActive,
			TOTPSecret:    admin.TOTPSecret.String,
			TOTPEnabled:   admin.TOTPEnabled,
			LoginAttempts: admin.LoginAttempts,
		}
		if admin.BackupCodes != nil {
			adminUser.BackupCodes = []string(admin.BackupCodes)
		}

		ctx := SetAdminInContext(r.Context(), adminUser)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *Handler) handleUnauthenticated(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/admin/api/") {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	h.serveLoginPage(w, r, "")
}

func (h *Handler) createSession(adminID int, ipAddress, userAgent string, is2FAVerified bool) (string, error) {
	sessionID, err := GenerateSecureSessionID()
	if err != nil {
		return "", err
	}

	expiresAt := time.Now().Add(sessionDuration)
	err = h.db.CreateAdminSession(sessionID, adminID, ipAddress, userAgent, expiresAt, is2FAVerified)
	if err != nil {
		return "", err
	}

	return sessionID, nil
}

func (h *Handler) serveLoginPage(w http.ResponseWriter, r *http.Request, errorMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	show2FA := r.URL.Query().Get("2fa") == "1"

	loginHTML := `<!DOCTYPE html>
<html lang="ru">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Link19 Admin - Login</title>
    <style>
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #0a0a0a; color: #fff; min-height: 100vh; display: flex; align-items: center; justify-content: center; }
        .login-box { background: #141414; padding: 2rem; border-radius: 12px; border: 1px solid #333; width: 100%; max-width: 400px; }
        h1 { font-size: 1.5rem; margin-bottom: 1.5rem; text-align: center; }
        .error { background: #ff4444; color: #fff; padding: 0.75rem; border-radius: 6px; margin-bottom: 1rem; }
        input { width: 100%; padding: 0.75rem; background: #0a0a0a; border: 1px solid #333; border-radius: 6px; color: #fff; font-size: 1rem; margin-bottom: 1rem; }
        input:focus { outline: none; border-color: #0088cc; }
        button { width: 100%; padding: 0.75rem; background: #0088cc; color: #fff; border: none; border-radius: 6px; font-size: 1rem; cursor: pointer; }
        button:hover { background: #0077b3; }
        .hint { color: #888; font-size: 0.85rem; margin-top: 1rem; text-align: center; }
    </style>
</head>
<body>
    <div class="login-box">
        <h1>Link19 Admin</h1>
        ` + func() string {
		if errorMsg != "" {
			return `<div class="error">` + errorMsg + `</div>`
		}
		return ""
	}()

	if show2FA {
		loginHTML += `
        <form method="POST" action="/admin/login/2fa">
            <input type="text" name="code" placeholder="2FA Code" pattern="[0-9]{6}" maxlength="6" required autofocus autocomplete="off">
            <button type="submit">Verify</button>
        </form>
        <p class="hint">Enter the 6-digit code from your authenticator app</p>
    </div>
</body>
</html>`
	} else {
		loginHTML += `
        <form method="POST" action="/admin/login">
            <input type="text" name="username" placeholder="Username" required autofocus autocomplete="username">
            <input type="password" name="password" placeholder="Password" required autocomplete="current-password">
            <button type="submit">Login</button>
        </form>
    </div>
</body>
</html>`
	}

	w.Write([]byte(loginHTML))
}

// Login handles login POST request
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		h.serveLoginPage(w, r, "")
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	ipAddress := getClientIP(r)
	userAgent := r.UserAgent()

	// Get admin from database
	admin, err := h.db.GetAdminByUsername(username)
	if err != nil {
		h.log.Error("Database error during login: %v", err)
		h.serveLoginPage(w, r, "An error occurred")
		return
	}

	if admin == nil {
		// Log failed attempt (unknown user)
		h.db.LogAdminLogin(0, username, false, "unknown_user", ipAddress, userAgent)
		h.serveLoginPage(w, r, "Invalid credentials")
		return
	}

	// Check if account is locked
	if admin.LockedUntil.Valid && time.Now().Before(admin.LockedUntil.Time) {
		h.db.LogAdminLogin(admin.ID, username, false, "account_locked", ipAddress, userAgent)
		h.serveLoginPage(w, r, "Account is temporarily locked. Try again later.")
		return
	}

	// Check if account is active
	if !admin.IsActive {
		h.db.LogAdminLogin(admin.ID, username, false, "account_disabled", ipAddress, userAgent)
		h.serveLoginPage(w, r, "Account is disabled")
		return
	}

	// Verify password with bcrypt
	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(password)); err != nil {
		h.db.IncrementLoginAttempts(admin.ID)
		h.db.LogAdminLogin(admin.ID, username, false, "invalid_password", ipAddress, userAgent)
		h.serveLoginPage(w, r, "Invalid credentials")
		return
	}

	// Password correct - check if 2FA is required
	if admin.TOTPEnabled {
		// Create session with 2FA pending
		sessionID, err := h.createSession(admin.ID, ipAddress, userAgent, false)
		if err != nil {
			h.log.Error("Failed to create session: %v", err)
			h.serveLoginPage(w, r, "An error occurred")
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    sessionID,
			Path:     "/admin",
			HttpOnly: true,
			Secure:   h.cfg.IsProduction(),
			MaxAge:   int(sessionDuration.Seconds()),
		})

		http.Redirect(w, r, "/admin/login?2fa=1", http.StatusSeeOther)
		return
	}

	// No 2FA - create full session
	sessionID, err := h.createSession(admin.ID, ipAddress, userAgent, true)
	if err != nil {
		h.log.Error("Failed to create session: %v", err)
		h.serveLoginPage(w, r, "An error occurred")
		return
	}

	// Update last login
	h.db.UpdateAdminLastLogin(admin.ID, ipAddress)
	h.db.LogAdminLogin(admin.ID, username, true, "", ipAddress, userAgent)

	// Audit log
	h.auditLogger.LogAdminAction(r, admin.ID, "login", map[string]string{
		"ip": ipAddress,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sessionID,
		Path:     "/admin",
		HttpOnly: true,
		Secure:   h.cfg.IsProduction(),
		MaxAge:   int(sessionDuration.Seconds()),
	})

	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// Login2FA handles 2FA verification
func (h *Handler) Login2FA(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		h.serveLoginPage(w, r, "")
		return
	}

	code := r.FormValue("code")
	ipAddress := getClientIP(r)
	userAgent := r.UserAgent()

	// Get session from cookie
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		h.serveLoginPage(w, r, "Session expired. Please login again.")
		return
	}

	session, err := h.db.GetAdminSession(cookie.Value)
	if err != nil || session == nil {
		h.serveLoginPage(w, r, "Session expired. Please login again.")
		return
	}

	// Get admin
	admin, err := h.db.GetAdminByID(session.AdminID)
	if err != nil || admin == nil {
		h.serveLoginPage(w, r, "Session expired. Please login again.")
		return
	}

	// Validate TOTP code
	if !ValidateTOTP(admin.TOTPSecret.String, code) {
		// Try backup code
		valid, _ := ValidateBackupCode(code, admin.BackupCodes)
		if !valid {
			h.db.LogAdminLogin(admin.ID, admin.Username, false, "invalid_2fa_code", ipAddress, userAgent)
			r.URL.RawQuery = "2fa=1"
			h.serveLoginPage(w, r, "Invalid code")
			return
		}
		// Use backup code
		h.db.UseBackupCode(admin.ID, code)
	}

	// Mark session as 2FA verified
	h.db.MarkSession2FAVerified(session.ID)
	h.db.UpdateAdminLastLogin(admin.ID, ipAddress)
	h.db.LogAdminLogin(admin.ID, admin.Username, true, "", ipAddress, userAgent)

	// Audit log
	h.auditLogger.LogAdminAction(r, admin.ID, "login_2fa_verified", map[string]string{
		"ip": ipAddress,
	})

	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// Logout handles logout
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		// Audit log before deleting session
		admin := GetAdminFromContext(r.Context())
		if admin != nil {
			h.auditLogger.LogAdminAction(r, admin.ID, "logout", nil)
		}
		h.db.DeleteAdminSession(cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:   sessionCookieName,
		Value:  "",
		Path:   "/admin",
		MaxAge: -1,
	})

	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

// Dashboard serves the main admin page
func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.template.Execute(w, nil); err != nil {
		h.log.Error("Failed to render admin template: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// ========================================
// Link API Handlers
// ========================================

// ListLinks returns paginated links with filters
func (h *Handler) ListLinks(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	userID, _ := strconv.ParseInt(r.URL.Query().Get("user_id"), 10, 64)

	filters := storage.LinkFilters{
		Search:    r.URL.Query().Get("search"),
		Status:    r.URL.Query().Get("status"),
		UserID:    userID,
		SortBy:    r.URL.Query().Get("sort_by"),
		SortOrder: r.URL.Query().Get("sort_order"),
	}

	links, total, err := h.db.GetAllLinks(limit, offset, filters)
	if err != nil {
		h.log.Error("Failed to get links: %v", err)
		h.jsonError(w, "Failed to get links", http.StatusInternalServerError)
		return
	}

	// SmartLinkInfo holds smart link configuration for API response
	type SmartLinkInfo struct {
		HasConfig  bool              `json:"has_config"`
		IOSUrl     string            `json:"ios_url,omitempty"`
		AndroidUrl string            `json:"android_url,omitempty"`
		DefaultUrl string            `json:"default_url,omitempty"`
		GeoTargets map[string]string `json:"geo_targets,omitempty"`
		GeoCount   int               `json:"geo_count"` // for quick display in table
	}

	// Transform to response format with calculated fields
	type linkResponse struct {
		ID            string  `json:"id"`
		ShortCode     string  `json:"short_code"`
		LongURL       string  `json:"long_url"`
		UserID        int64   `json:"user_id"`
		Username      string  `json:"username"`
		CreatedAt     string  `json:"created_at"`
		ExpiresAt     *string `json:"expires_at"`
		IsBlocked     bool    `json:"is_blocked"`
		BlockedReason string  `json:"blocked_reason"`
		BlockedAt     *string `json:"blocked_at,omitempty"`
		Status        string  `json:"status"`
		TimeRemaining string  `json:"time_remaining"`
		// Abuse protection fields
		State            string   `json:"state"`
		RiskScore        int      `json:"risk_score"`
		RiskFactors      []string `json:"risk_factors,omitempty"`
		QuarantineReason string   `json:"quarantine_reason,omitempty"`
		// Smart link info
		SmartLink *SmartLinkInfo `json:"smart_link,omitempty"`
		// Soft delete fields
		IsDeleted bool    `json:"is_deleted"`
		DeletedAt *string `json:"deleted_at,omitempty"`
	}

	var response []linkResponse
	for _, r := range links {
		lr := linkResponse{
			ID:               r.Link.ID,
			ShortCode:        r.Link.ShortCode,
			LongURL:          r.Link.LongURL,
			UserID:           r.Link.UserID,
			Username:         r.Username,
			CreatedAt:        r.Link.CreatedAt.Format(time.RFC3339),
			IsBlocked:        r.Link.IsBlocked,
			BlockedReason:    r.Link.BlockedReason,
			Status:           r.Link.ExpiryStatus(),
			State:            r.Link.State,
			RiskScore:        r.Link.RiskScore,
			QuarantineReason: r.Link.QuarantineReason,
		}

		if r.Link.ExpiresAt != nil {
			exp := r.Link.ExpiresAt.Format(time.RFC3339)
			lr.ExpiresAt = &exp
			lr.TimeRemaining = formatDuration(r.Link.TimeUntilExpiry())
		}

		// Add blocked_at timestamp
		if r.Link.BlockedAt != nil {
			ba := r.Link.BlockedAt.Format(time.RFC3339)
			lr.BlockedAt = &ba
		}

		// Parse risk_factors from JSONB
		if r.Link.RiskFactors != nil && len(r.Link.RiskFactors) > 0 {
			var factors []string
			if err := json.Unmarshal(r.Link.RiskFactors, &factors); err == nil {
				lr.RiskFactors = factors
			}
		}

		// Add smart link info
		if r.Link.SmartLinkConfig != nil {
			geoCount := 0
			if r.Link.SmartLinkConfig.GeoTargets != nil {
				geoCount = len(r.Link.SmartLinkConfig.GeoTargets)
			}
			lr.SmartLink = &SmartLinkInfo{
				HasConfig:  true,
				IOSUrl:     r.Link.SmartLinkConfig.IOSUrl,
				AndroidUrl: r.Link.SmartLinkConfig.AndroidUrl,
				DefaultUrl: r.Link.SmartLinkConfig.DefaultUrl,
				GeoTargets: r.Link.SmartLinkConfig.GeoTargets,
				GeoCount:   geoCount,
			}
		}

		// Add soft delete info
		lr.IsDeleted = r.Link.IsDeleted
		if r.Link.DeletedAt != nil {
			da := r.Link.DeletedAt.Format(time.RFC3339)
			lr.DeletedAt = &da
		}

		response = append(response, lr)
	}

	h.jsonResponse(w, map[string]interface{}{
		"links": response,
		"total": total,
		"limit": limit,
		"offset": offset,
	})
}

// EditLink updates a link's URL
func (h *Handler) EditLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	var req struct {
		LongURL string `json:"long_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.LongURL == "" {
		h.jsonError(w, "URL is required", http.StatusBadRequest)
		return
	}

	if err := h.db.UpdateLinkURL(shortCode, req.LongURL); err != nil {
		h.log.Error("Failed to update link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// DeleteLink soft-deletes a link
func (h *Handler) DeleteLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	if err := h.db.AdminSoftDeleteLink(shortCode); err != nil {
		h.log.Error("Failed to soft delete link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "soft_delete", nil, map[string]interface{}{"is_deleted": true}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// RestoreLink restores a soft-deleted link
func (h *Handler) RestoreLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	shortCode = strings.TrimSuffix(shortCode, "/restore")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	if err := h.db.AdminRestoreLink(shortCode); err != nil {
		h.log.Error("Failed to restore link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "restore", map[string]interface{}{"is_deleted": true}, map[string]interface{}{"is_deleted": false}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// PermanentDeleteLink permanently deletes a link from the database
func (h *Handler) PermanentDeleteLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	shortCode = strings.TrimSuffix(shortCode, "/permanent")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	if err := h.db.AdminDeleteLink(shortCode); err != nil {
		h.log.Error("Failed to permanently delete link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "permanent_delete", nil, nil, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// BlockLink blocks a link
func (h *Handler) BlockLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	shortCode = strings.TrimSuffix(shortCode, "/block")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	var req struct {
		Reason string `json:"reason"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	if err := h.db.BlockLink(shortCode, req.Reason); err != nil {
		h.log.Error("Failed to block link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "block", nil, map[string]interface{}{"blocked": true}, req.Reason)

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// UnblockLink unblocks a link
func (h *Handler) UnblockLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	shortCode = strings.TrimSuffix(shortCode, "/unblock")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	// Get link details for event creation
	link, _ := h.db.GetLink(shortCode)

	if err := h.db.UnblockLink(shortCode); err != nil {
		h.log.Error("Failed to unblock link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Create unblocked event for link owner
	if link != nil && link.UserID > 0 {
		_ = h.db.CreateEvent(
			link.UserID,
			&link.ID,
			storage.EventTypeUnblocked,
			storage.EventSeverityInfo,
			fmt.Sprintf("Ссылка %s разблокирована", shortCode),
			nil,
			nil,
		)
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "unblock", map[string]interface{}{"blocked": true}, map[string]interface{}{"blocked": false}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ExtendLink extends link expiration
func (h *Handler) ExtendLink(w http.ResponseWriter, r *http.Request) {
	shortCode := extractPathParam(r.URL.Path, "/admin/api/links/")
	shortCode = strings.TrimSuffix(shortCode, "/extend")
	if shortCode == "" {
		h.jsonError(w, "Missing short code", http.StatusBadRequest)
		return
	}

	var req struct {
		Hours int `json:"hours"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	if req.Hours <= 0 {
		req.Hours = 48
	}

	if err := h.db.ExtendLinkExpiry(shortCode, req.Hours); err != nil {
		h.log.Error("Failed to extend link: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogLinkAction(r, shortCode, "extend", nil, map[string]interface{}{"extended_hours": req.Hours}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ========================================
// User API Handlers
// ========================================

// ListUsers returns paginated users with filters
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	filters := storage.UserFilters{
		Search:    r.URL.Query().Get("search"),
		Status:    r.URL.Query().Get("status"),
		Plan:      r.URL.Query().Get("plan"),
		SortBy:    r.URL.Query().Get("sort_by"),
		SortOrder: r.URL.Query().Get("sort_order"),
	}

	users, total, err := h.db.GetAllUsers(limit, offset, filters)
	if err != nil {
		h.log.Error("Failed to get users: %v", err)
		h.jsonError(w, "Failed to get users", http.StatusInternalServerError)
		return
	}

	// Transform to response format
	type userResponse struct {
		TelegramID        int64   `json:"telegram_id"`
		Username          string  `json:"username"`
		SubscriptionType  string  `json:"subscription_type"`
		SubscriptionUntil *string `json:"subscription_until"`
		CreatedAt         string  `json:"created_at"`
		IsBlocked         bool    `json:"is_blocked"`
		BlockType         string  `json:"block_type"`
		BlockedReason     string  `json:"blocked_reason"`
		LinkCount         int     `json:"link_count"`
		IsPremium         bool    `json:"is_premium"`
	}

	var response []userResponse
	for _, r := range users {
		ur := userResponse{
			TelegramID:       r.User.TelegramID,
			Username:         r.User.Username,
			SubscriptionType: r.User.SubscriptionType,
			CreatedAt:        r.User.CreatedAt.Format(time.RFC3339),
			IsBlocked:        r.User.IsBlocked,
			BlockType:        r.User.BlockType,
			BlockedReason:    r.User.BlockedReason,
			LinkCount:        r.LinkCount,
			IsPremium:        r.User.IsSubscribed(),
		}

		if r.User.SubscriptionUntil != nil {
			sub := r.User.SubscriptionUntil.Format(time.RFC3339)
			ur.SubscriptionUntil = &sub
		}

		response = append(response, ur)
	}

	h.jsonResponse(w, map[string]interface{}{
		"users":  response,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// BlockUser blocks a user
func (h *Handler) BlockUser(w http.ResponseWriter, r *http.Request) {
	userID := extractUserID(r.URL.Path, "/admin/api/users/", "/block")
	if userID == 0 {
		h.jsonError(w, "Invalid user ID", http.StatusBadRequest)
		return
	}

	var req struct {
		BlockType string `json:"block_type"`
		Reason    string `json:"reason"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	if req.BlockType != "full" && req.BlockType != "soft" {
		req.BlockType = "soft"
	}

	if err := h.db.BlockUser(userID, req.BlockType, req.Reason); err != nil {
		h.log.Error("Failed to block user: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogUserAction(r, userID, "block", nil, map[string]interface{}{
		"block_type": req.BlockType,
	}, req.Reason)

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// UnblockUser unblocks a user
func (h *Handler) UnblockUser(w http.ResponseWriter, r *http.Request) {
	userID := extractUserID(r.URL.Path, "/admin/api/users/", "/unblock")
	if userID == 0 {
		h.jsonError(w, "Invalid user ID", http.StatusBadRequest)
		return
	}

	if err := h.db.UnblockUser(userID); err != nil {
		h.log.Error("Failed to unblock user: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogUserAction(r, userID, "unblock", map[string]interface{}{"blocked": true}, map[string]interface{}{"blocked": false}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// GrantPremium grants premium to a user
func (h *Handler) GrantPremium(w http.ResponseWriter, r *http.Request) {
	userID := extractUserID(r.URL.Path, "/admin/api/users/", "/premium")
	if userID == 0 {
		h.jsonError(w, "Invalid user ID", http.StatusBadRequest)
		return
	}

	var req struct {
		Days    int    `json:"days"`
		SubType string `json:"subscription_type"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	if req.SubType == "" {
		req.SubType = "monthly"
	}

	// Handle lifetime subscription
	if req.SubType == "lifetime" {
		if err := h.db.GrantLifetimePremium(userID); err != nil {
			h.log.Error("Failed to grant lifetime premium: %v", err)
			h.jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Audit log
		h.auditLogger.LogUserAction(r, userID, "grant_premium", nil, map[string]interface{}{
			"subscription_type": "lifetime",
		}, "")
	} else {
		if req.Days <= 0 {
			req.Days = 30
		}
		if err := h.db.GrantPremium(userID, req.Days, req.SubType); err != nil {
			h.log.Error("Failed to grant premium: %v", err)
			h.jsonError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Audit log
		h.auditLogger.LogUserAction(r, userID, "grant_premium", nil, map[string]interface{}{
			"subscription_type": req.SubType,
			"days":              req.Days,
		}, "")
	}

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// RevokePremium removes premium from a user
func (h *Handler) RevokePremium(w http.ResponseWriter, r *http.Request) {
	userID := extractUserID(r.URL.Path, "/admin/api/users/", "/revoke-premium")
	if userID == 0 {
		h.jsonError(w, "Invalid user ID", http.StatusBadRequest)
		return
	}

	if err := h.db.RevokePremium(userID); err != nil {
		h.log.Error("Failed to revoke premium: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogUserAction(r, userID, "revoke_premium", map[string]interface{}{
		"had_premium": true,
	}, map[string]interface{}{
		"subscription_type": "free",
	}, "")

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ========================================
// Payments API Handlers
// ========================================

// ListPayments returns all payments with pagination
func (h *Handler) ListPayments(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	payments, total, err := h.db.GetAllPayments(limit, offset)
	if err != nil {
		h.log.Error("Failed to get payments: %v", err)
		h.jsonError(w, "Failed to get payments", http.StatusInternalServerError)
		return
	}

	// Transform to response format with user info
	type paymentResponse struct {
		ID                string `json:"id"`
		UserID            int64  `json:"user_id"`
		Username          string `json:"username"`
		Amount            int    `json:"amount"`
		Currency          string `json:"currency"`
		Status            string `json:"status"`
		Provider          string `json:"provider"`
		ProviderPaymentID string `json:"provider_payment_id"`
		CreatedAt         string `json:"created_at"`
	}

	var response []paymentResponse
	for _, p := range payments {
		// Get username for user
		username := ""
		user, err := h.db.GetUser(p.UserID)
		if err == nil && user != nil {
			username = user.Username
		}

		response = append(response, paymentResponse{
			ID:                p.ID,
			UserID:            p.UserID,
			Username:          username,
			Amount:            p.Amount,
			Currency:          p.Currency,
			Status:            p.Status,
			Provider:          p.Provider,
			ProviderPaymentID: p.ProviderPaymentID,
			CreatedAt:         p.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}

	h.jsonResponse(w, map[string]interface{}{
		"payments": response,
		"total":    total,
		"limit":    limit,
		"offset":   offset,
	})
}

// ========================================
// Bulk Actions
// ========================================

// BulkLinksAction handles bulk operations on links
func (h *Handler) BulkLinksAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action     string   `json:"action"`
		ShortCodes []string `json:"short_codes"`
		Reason     string   `json:"reason"`
		Hours      int      `json:"hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if len(req.ShortCodes) == 0 {
		h.jsonError(w, "No links selected", http.StatusBadRequest)
		return
	}

	var affected int
	var err error

	switch req.Action {
	case "delete":
		affected, err = h.db.BulkDeleteLinks(req.ShortCodes)
	case "block":
		affected, err = h.db.BulkBlockLinks(req.ShortCodes, req.Reason)
	case "unblock":
		affected, err = h.db.BulkUnblockLinks(req.ShortCodes)
	case "extend":
		if req.Hours <= 0 {
			req.Hours = 48
		}
		affected, err = h.db.BulkExtendLinks(req.ShortCodes, req.Hours)
	default:
		h.jsonError(w, "Unknown action", http.StatusBadRequest)
		return
	}

	if err != nil {
		h.log.Error("Bulk action failed: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Audit log for bulk action
	for _, code := range req.ShortCodes {
		h.auditLogger.LogLinkAction(r, code, "bulk_"+req.Action, nil, map[string]interface{}{
			"bulk_operation": true,
			"affected_count": affected,
		}, req.Reason)
	}

	h.jsonResponse(w, map[string]interface{}{
		"status":   "ok",
		"affected": affected,
	})
}

// ========================================
// Export
// ========================================

// ExportLinks exports links to CSV
func (h *Handler) ExportLinks(w http.ResponseWriter, r *http.Request) {
	filters := storage.LinkFilters{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
	}

	links, _, err := h.db.GetAllLinks(10000, 0, filters)
	if err != nil {
		h.log.Error("Failed to export links: %v", err)
		h.jsonError(w, "Failed to export", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=links.csv")

	writer := csv.NewWriter(w)
	writer.Write([]string{"Short Code", "Long URL", "User ID", "Username", "Created At", "Expires At", "Status"})

	for _, l := range links {
		expiresAt := ""
		if l.Link.ExpiresAt != nil {
			expiresAt = l.Link.ExpiresAt.Format(time.RFC3339)
		}
		writer.Write([]string{
			l.Link.ShortCode,
			l.Link.LongURL,
			strconv.FormatInt(l.Link.UserID, 10),
			l.Username,
			l.Link.CreatedAt.Format(time.RFC3339),
			expiresAt,
			l.Link.ExpiryStatus(),
		})
	}
	writer.Flush()
}

// ExportUsers exports users to CSV
func (h *Handler) ExportUsers(w http.ResponseWriter, r *http.Request) {
	filters := storage.UserFilters{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
		Plan:   r.URL.Query().Get("plan"),
	}

	users, _, err := h.db.GetAllUsers(10000, 0, filters)
	if err != nil {
		h.log.Error("Failed to export users: %v", err)
		h.jsonError(w, "Failed to export", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=users.csv")

	writer := csv.NewWriter(w)
	writer.Write([]string{"Telegram ID", "Username", "Plan", "Subscription Until", "Created At", "Is Blocked", "Link Count"})

	for _, u := range users {
		subUntil := ""
		if u.User.SubscriptionUntil != nil {
			subUntil = u.User.SubscriptionUntil.Format(time.RFC3339)
		}
		writer.Write([]string{
			strconv.FormatInt(u.User.TelegramID, 10),
			u.User.Username,
			u.User.SubscriptionType,
			subUntil,
			u.User.CreatedAt.Format(time.RFC3339),
			strconv.FormatBool(u.User.IsBlocked),
			strconv.Itoa(u.LinkCount),
		})
	}
	writer.Flush()
}

// ========================================
// Server Management
// ========================================

const projectDir = "/app/project"
const commandTimeout = 5 * time.Minute

// ServerInfo returns server version and status
func (h *Handler) ServerInfo(w http.ResponseWriter, r *http.Request) {
	version := h.readVersion()
	h.jsonResponse(w, map[string]interface{}{
		"status":  "ok",
		"version": version,
	})
}

// RestartServer restarts docker containers
func (h *Handler) RestartServer(w http.ResponseWriter, r *http.Request) {
	h.log.Info("Admin initiated server restart")

	output, err := h.executeCommand("docker-compose", "restart", "api", "bot")
	if err != nil {
		h.log.Error("Restart failed: %v", err)
		h.jsonError(w, fmt.Sprintf("Restart failed: %v", err), http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogServerAction(r, "restart", map[string]interface{}{
		"services": []string{"api", "bot"},
		"success":  true,
	})

	h.jsonResponse(w, map[string]interface{}{
		"status": "ok",
		"output": output,
	})
}

// UpdateServer pulls from git, bumps version, rebuilds and restarts
func (h *Handler) UpdateServer(w http.ResponseWriter, r *http.Request) {
	h.log.Info("Admin initiated server update")

	var outputs []string

	// 1. Git pull
	output, err := h.executeCommand("git", "pull", "origin", "main")
	if err != nil {
		h.log.Error("Git pull failed: %v", err)
		h.jsonError(w, fmt.Sprintf("Git pull failed: %v\n%s", err, output), http.StatusInternalServerError)
		return
	}
	outputs = append(outputs, "Git pull: "+output)

	// 2. Bump version
	output, err = h.executeCommand("./scripts/version.sh")
	if err != nil {
		h.log.Error("Version bump failed: %v", err)
		h.jsonError(w, fmt.Sprintf("Version bump failed: %v", err), http.StatusInternalServerError)
		return
	}
	newVersion := strings.TrimSpace(output)
	outputs = append(outputs, "New version: "+newVersion)

	// 3. Docker build
	output, err = h.executeCommand("docker-compose", "build", "--no-cache", "api", "bot")
	if err != nil {
		h.log.Error("Docker build failed: %v", err)
		h.jsonError(w, fmt.Sprintf("Docker build failed: %v", err), http.StatusInternalServerError)
		return
	}
	outputs = append(outputs, "Docker build: OK")

	// 4. Docker up
	output, err = h.executeCommand("docker-compose", "up", "-d", "api", "bot")
	if err != nil {
		h.log.Error("Docker up failed: %v", err)
		h.jsonError(w, fmt.Sprintf("Docker up failed: %v", err), http.StatusInternalServerError)
		return
	}
	outputs = append(outputs, "Docker up: OK")

	h.log.Info("Server updated to version %s", newVersion)

	// Audit log
	h.auditLogger.LogServerAction(r, "update", map[string]interface{}{
		"new_version": newVersion,
		"success":     true,
	})

	h.jsonResponse(w, map[string]interface{}{
		"status":  "ok",
		"version": newVersion,
		"output":  strings.Join(outputs, "\n"),
	})
}

func (h *Handler) readVersion() string {
	versionFile := filepath.Join(projectDir, "VERSION")
	data, err := os.ReadFile(versionFile)
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(data))
}

func (h *Handler) executeCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = projectDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		if stderr.Len() > 0 {
			return stderr.String(), err
		}
		return "", err
	}

	return stdout.String(), nil
}

// ========================================
// Abuse Dashboard Handlers
// ========================================

// AbuseStatus returns source health status
func (h *Handler) AbuseStatus(w http.ResponseWriter, r *http.Request) {
	if h.pipeline == nil {
		h.jsonError(w, "Abuse pipeline not configured", http.StatusServiceUnavailable)
		return
	}

	listUpdater := h.pipeline.GetListUpdater()
	if listUpdater == nil {
		h.jsonError(w, "List updater not available", http.StatusServiceUnavailable)
		return
	}

	status := listUpdater.GetStatus()

	type sourceStatusResponse struct {
		Name         string `json:"name"`
		Healthy      bool   `json:"healthy"`
		EntryCount   int    `json:"entry_count"`
		LastUpdate   string `json:"last_update"`
		StaleMinutes int    `json:"stale_minutes"`
	}

	var sources []sourceStatusResponse
	allHealthy := true

	for name, src := range status {
		sources = append(sources, sourceStatusResponse{
			Name:         name,
			Healthy:      !src.Stale && src.EntryCount > 0,
			EntryCount:   src.EntryCount,
			LastUpdate:   src.LastUpdate.Format(time.RFC3339),
			StaleMinutes: src.StaleMinutes,
		})
		if src.Stale || src.EntryCount == 0 {
			allHealthy = false
		}
	}

	h.jsonResponse(w, map[string]interface{}{
		"sources": sources,
		"healthy": allHealthy,
	})
}

// AbuseStats returns abuse statistics for last 24h
func (h *Handler) AbuseStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.db.GetAbuseStats()
	if err != nil {
		h.log.Error("Failed to get abuse stats: %v", err)
		h.jsonError(w, "Failed to get statistics", http.StatusInternalServerError)
		return
	}

	h.jsonResponse(w, stats)
}

// ListReports returns paginated abuse reports
func (h *Handler) ListReports(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}

	reports, total, err := h.db.GetAbuseReports(limit, offset, status)
	if err != nil {
		h.log.Error("Failed to get abuse reports: %v", err)
		h.jsonError(w, "Failed to get reports", http.StatusInternalServerError)
		return
	}

	h.jsonResponse(w, map[string]interface{}{
		"reports": reports,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}

// ResolveReport marks a report as resolved
func (h *Handler) ResolveReport(w http.ResponseWriter, r *http.Request) {
	reportID := extractPathParam(r.URL.Path, "/admin/api/abuse/reports/")
	reportID = strings.TrimSuffix(reportID, "/resolve")
	if reportID == "" {
		h.jsonError(w, "Missing report ID", http.StatusBadRequest)
		return
	}

	var req struct {
		Action string `json:"action"` // "block", "ignore", "invalid"
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Action != "block" && req.Action != "ignore" && req.Action != "invalid" {
		h.jsonError(w, "Invalid action. Valid actions: block, ignore, invalid", http.StatusBadRequest)
		return
	}

	// Map action to status
	statusMap := map[string]string{
		"block":   "valid",
		"ignore":  "invalid",
		"invalid": "invalid",
	}

	if err := h.db.ResolveReport(reportID, statusMap[req.Action], req.Note); err != nil {
		h.log.Error("Failed to resolve report: %v", err)
		h.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// If action is "block", also block the link
	if req.Action == "block" {
		shortCode, err := h.db.GetShortCodeByReportID(reportID)
		if err == nil && shortCode != "" {
			reason := "Abuse report"
			if req.Note != "" {
				reason = "Abuse report: " + req.Note
			}
			if err := h.db.BlockLink(shortCode, reason); err != nil {
				h.log.Error("Failed to block link from report: %v", err)
			}
		}
	}

	h.log.Info("Resolved abuse report %s with action %s", reportID, req.Action)
	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ForceUpdateSources triggers immediate source update
func (h *Handler) ForceUpdateSources(w http.ResponseWriter, r *http.Request) {
	if h.pipeline == nil {
		h.jsonError(w, "Abuse pipeline not configured", http.StatusServiceUnavailable)
		return
	}

	listUpdater := h.pipeline.GetListUpdater()
	if listUpdater == nil {
		h.jsonError(w, "List updater not available", http.StatusServiceUnavailable)
		return
	}

	// Trigger update in background
	go func() {
		h.log.Info("Admin triggered force update of abuse sources")
		if err := listUpdater.ForceUpdate(); err != nil {
			h.log.Error("Force update failed: %v", err)
		} else {
			h.log.Info("Force update completed successfully")
		}
	}()

	h.jsonResponse(w, map[string]string{"status": "update_triggered"})
}

// ========================================
// 2FA Management
// ========================================

// Setup2FA initiates 2FA setup for the current admin
func (h *Handler) Setup2FA(w http.ResponseWriter, r *http.Request) {
	admin := GetAdminFromContext(r.Context())
	if admin == nil {
		h.jsonError(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Generate new TOTP secret
	secret, err := GenerateTOTPSecret()
	if err != nil {
		h.log.Error("Failed to generate TOTP secret: %v", err)
		h.jsonError(w, "Failed to generate secret", http.StatusInternalServerError)
		return
	}

	// Save secret (not yet enabled)
	if err := h.db.SaveTOTPSecret(admin.ID, secret); err != nil {
		h.log.Error("Failed to save TOTP secret: %v", err)
		h.jsonError(w, "Failed to save secret", http.StatusInternalServerError)
		return
	}

	// Generate QR URL
	qrURL := GenerateTOTPURL(secret, admin.Username)

	h.jsonResponse(w, map[string]string{
		"secret": secret,
		"qr_url": qrURL,
	})
}

// Verify2FA verifies and enables 2FA for the current admin
func (h *Handler) Verify2FA(w http.ResponseWriter, r *http.Request) {
	admin := GetAdminFromContext(r.Context())
	if admin == nil {
		h.jsonError(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}

	// Get current admin with TOTP secret from DB
	dbAdmin, err := h.db.GetAdminByID(admin.ID)
	if err != nil || dbAdmin == nil {
		h.jsonError(w, "Admin not found", http.StatusNotFound)
		return
	}

	// Validate the code against the secret
	if !ValidateTOTP(dbAdmin.TOTPSecret.String, req.Code) {
		h.jsonError(w, "Invalid code", http.StatusBadRequest)
		return
	}

	// Enable 2FA
	if err := h.db.EnableTOTP(admin.ID); err != nil {
		h.log.Error("Failed to enable TOTP: %v", err)
		h.jsonError(w, "Failed to enable 2FA", http.StatusInternalServerError)
		return
	}

	// Generate backup codes
	backupCodes, err := GenerateBackupCodes(10)
	if err != nil {
		h.log.Error("Failed to generate backup codes: %v", err)
		h.jsonError(w, "Failed to generate backup codes", http.StatusInternalServerError)
		return
	}

	// Save backup codes
	if err := h.db.SaveBackupCodes(admin.ID, backupCodes); err != nil {
		h.log.Error("Failed to save backup codes: %v", err)
		h.jsonError(w, "Failed to save backup codes", http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogAdminAction(r, admin.ID, "2fa_enabled", nil)

	h.jsonResponse(w, map[string]interface{}{
		"enabled":      true,
		"backup_codes": backupCodes,
	})
}

// Disable2FA disables 2FA for the current admin
func (h *Handler) Disable2FA(w http.ResponseWriter, r *http.Request) {
	admin := GetAdminFromContext(r.Context())
	if admin == nil {
		h.jsonError(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}

	// Verify password before disabling 2FA
	dbAdmin, err := h.db.GetAdminByID(admin.ID)
	if err != nil || dbAdmin == nil {
		h.jsonError(w, "Admin not found", http.StatusNotFound)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(dbAdmin.PasswordHash), []byte(req.Password)); err != nil {
		h.jsonError(w, "Invalid password", http.StatusBadRequest)
		return
	}

	// Disable 2FA
	if err := h.db.DisableTOTP(admin.ID); err != nil {
		h.log.Error("Failed to disable TOTP: %v", err)
		h.jsonError(w, "Failed to disable 2FA", http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogAdminAction(r, admin.ID, "2fa_disabled", nil)

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ========================================
// Audit Log
// ========================================

// GetAuditLog returns audit log entries
func (h *Handler) GetAuditLog(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}

	entityType := r.URL.Query().Get("entity_type")
	entityID := r.URL.Query().Get("entity_id")
	actorID, _ := strconv.ParseInt(r.URL.Query().Get("actor_id"), 10, 64)

	entries, total, err := h.db.GetAuditLog(limit, offset, entityType, entityID, actorID)
	if err != nil {
		h.log.Error("Failed to get audit log: %v", err)
		h.jsonError(w, "Failed to get audit log", http.StatusInternalServerError)
		return
	}

	h.jsonResponse(w, map[string]interface{}{
		"entries": entries,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}

// ========================================
// Current Admin Info
// ========================================

// GetCurrentAdmin returns info about the current admin
func (h *Handler) GetCurrentAdmin(w http.ResponseWriter, r *http.Request) {
	admin := GetAdminFromContext(r.Context())
	if admin == nil {
		h.jsonError(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	h.jsonResponse(w, map[string]interface{}{
		"id":           admin.ID,
		"username":     admin.Username,
		"role":         admin.Role,
		"totp_enabled": admin.TOTPEnabled,
	})
}

// ChangePassword changes the current admin's password
func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	admin := GetAdminFromContext(r.Context())
	if admin == nil {
		h.jsonError(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}

	if len(req.NewPassword) < 8 {
		h.jsonError(w, "Password must be at least 8 characters", http.StatusBadRequest)
		return
	}

	// Verify current password
	dbAdmin, err := h.db.GetAdminByID(admin.ID)
	if err != nil || dbAdmin == nil {
		h.jsonError(w, "Admin not found", http.StatusNotFound)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(dbAdmin.PasswordHash), []byte(req.CurrentPassword)); err != nil {
		h.jsonError(w, "Invalid current password", http.StatusBadRequest)
		return
	}

	// Hash new password
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		h.log.Error("Failed to hash password: %v", err)
		h.jsonError(w, "Failed to change password", http.StatusInternalServerError)
		return
	}

	// Update password
	if err := h.db.UpdateAdminPassword(admin.ID, string(newHash)); err != nil {
		h.log.Error("Failed to update password: %v", err)
		h.jsonError(w, "Failed to change password", http.StatusInternalServerError)
		return
	}

	// Audit log
	h.auditLogger.LogAdminAction(r, admin.ID, "password_changed", nil)

	h.jsonResponse(w, map[string]string{"status": "ok"})
}

// ========================================
// Helpers
// ========================================

func (h *Handler) jsonResponse(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (h *Handler) jsonError(w http.ResponseWriter, message string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func extractPathParam(path, prefix string) string {
	path = strings.TrimPrefix(path, prefix)
	parts := strings.Split(path, "/")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func extractUserID(path, prefix, suffix string) int64 {
	path = strings.TrimPrefix(path, prefix)
	path = strings.TrimSuffix(path, suffix)
	id, _ := strconv.ParseInt(path, 10, 64)
	return id
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		return "expired"
	}

	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60

	if hours >= 24 {
		days := hours / 24
		hours = hours % 24
		return fmt.Sprintf("%dd %dh", days, hours)
	}

	return fmt.Sprintf("%dh %dm", hours, minutes)
}

func getClientIP(r *http.Request) string {
	// Check X-Forwarded-For header first
	xff := r.Header.Get("X-Forwarded-For")
	if xff != "" {
		// Take the first IP in the chain
		for i, char := range xff {
			if char == ',' {
				return xff[:i]
			}
		}
		return xff
	}

	// Check X-Real-IP header
	xri := r.Header.Get("X-Real-IP")
	if xri != "" {
		return xri
	}

	// Fall back to RemoteAddr
	return r.RemoteAddr
}
