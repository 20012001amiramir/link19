package challenge

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"redirectpro/internal/security"
	"redirectpro/pkg/logger"
)

//go:embed challenge.html
var challengeHTML string

const (
	CookieName     = "link19_verified"
	CookieMaxAge   = 24 * time.Hour // Valid for 24 hours
	BypassPaths    = "/health,/api/,/admin/,/verify-human,/.well-known/"
)

// ChallengeMiddleware handles human verification challenge
type ChallengeMiddleware struct {
	template      *template.Template
	turnstile     *security.TurnstileVerifier
	siteKey       string
	secretKey     string
	logger        *logger.Logger
	enabled       bool
}

// Config holds challenge middleware configuration
type Config struct {
	TurnstileVerifier *security.TurnstileVerifier
	TurnstileSiteKey  string
	SecretKey         string // For signing cookies
	Logger            *logger.Logger
	Enabled           bool
}

// CookieData represents the signed cookie payload
type CookieData struct {
	IP        string `json:"ip"`
	ExpiresAt int64  `json:"exp"`
}

// New creates a new challenge middleware
func New(cfg Config) (*ChallengeMiddleware, error) {
	if !cfg.Enabled {
		return &ChallengeMiddleware{enabled: false}, nil
	}

	tmpl, err := template.New("challenge").Parse(challengeHTML)
	if err != nil {
		return nil, fmt.Errorf("failed to parse challenge template: %w", err)
	}

	return &ChallengeMiddleware{
		template:  tmpl,
		turnstile: cfg.TurnstileVerifier,
		siteKey:   cfg.TurnstileSiteKey,
		secretKey: cfg.SecretKey,
		logger:    cfg.Logger,
		enabled:   cfg.Enabled,
	}, nil
}

// Middleware returns the HTTP middleware handler
func (c *ChallengeMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip if not enabled
		if !c.enabled {
			next.ServeHTTP(w, r)
			return
		}

		// Skip certain paths
		path := r.URL.Path
		for _, bypass := range strings.Split(BypassPaths, ",") {
			if strings.HasPrefix(path, bypass) || path == bypass {
				next.ServeHTTP(w, r)
				return
			}
		}

		// Check for valid cookie
		if c.isVerified(r) {
			next.ServeHTTP(w, r)
			return
		}

		// Show challenge page
		c.serveChallenge(w, r)
	})
}

// isVerified checks if the user has a valid verification cookie
func (c *ChallengeMiddleware) isVerified(r *http.Request) bool {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return false
	}

	// Parse and verify cookie
	data, err := c.parseCookie(cookie.Value)
	if err != nil {
		return false
	}

	// Check expiration
	if time.Now().Unix() > data.ExpiresAt {
		return false
	}

	// Optionally check IP (can be disabled for mobile users)
	// clientIP := getClientIP(r)
	// if data.IP != clientIP {
	//     return false
	// }

	return true
}

// serveChallenge serves the challenge HTML page
func (c *ChallengeMiddleware) serveChallenge(w http.ResponseWriter, r *http.Request) {
	data := struct {
		SiteKey     string
		ReturnURL   string
	}{
		SiteKey:   c.siteKey,
		ReturnURL: r.URL.RequestURI(),
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.WriteHeader(http.StatusForbidden) // 403 until verified

	if err := c.template.Execute(w, data); err != nil {
		c.logger.Error("Failed to render challenge page: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// VerifyHandler handles the Turnstile verification POST request
func (c *ChallengeMiddleware) VerifyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get Turnstile token
	token := r.FormValue("cf-turnstile-response")
	if token == "" {
		http.Error(w, "Missing Turnstile token", http.StatusBadRequest)
		return
	}

	// Get return URL
	returnURL := r.FormValue("return_url")
	if returnURL == "" {
		returnURL = "/"
	}

	// Verify with Turnstile
	clientIP := getClientIP(r)
	if c.turnstile != nil {
		if err := c.turnstile.Verify(r.Context(), token, clientIP); err != nil {
			c.logger.Warn("Turnstile verification failed for %s: %v", clientIP, err)
			http.Error(w, "Verification failed", http.StatusForbidden)
			return
		}
	}

	// Create signed cookie
	cookieValue, err := c.createCookie(clientIP)
	if err != nil {
		c.logger.Error("Failed to create verification cookie: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Set cookie
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    cookieValue,
		Path:     "/",
		MaxAge:   int(CookieMaxAge.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	c.logger.Info("Human verification passed for IP: %s", clientIP)

	// Redirect back to original URL
	http.Redirect(w, r, returnURL, http.StatusFound)
}

// createCookie creates a signed cookie value
func (c *ChallengeMiddleware) createCookie(ip string) (string, error) {
	data := CookieData{
		IP:        ip,
		ExpiresAt: time.Now().Add(CookieMaxAge).Unix(),
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return "", err
	}

	// Create HMAC signature
	h := hmac.New(sha256.New, []byte(c.secretKey))
	h.Write(payload)
	signature := h.Sum(nil)

	// Encode: base64(payload).base64(signature)
	return base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(signature), nil
}

// parseCookie parses and verifies a signed cookie value
func (c *ChallengeMiddleware) parseCookie(value string) (*CookieData, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid cookie format")
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("invalid payload encoding")
	}

	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("invalid signature encoding")
	}

	// Verify HMAC
	h := hmac.New(sha256.New, []byte(c.secretKey))
	h.Write(payload)
	expectedSig := h.Sum(nil)

	if !hmac.Equal(signature, expectedSig) {
		return nil, fmt.Errorf("invalid signature")
	}

	// Parse payload
	var data CookieData
	if err := json.Unmarshal(payload, &data); err != nil {
		return nil, fmt.Errorf("invalid payload")
	}

	return &data, nil
}

// getClientIP extracts the client IP from the request
func getClientIP(r *http.Request) string {
	// Check X-Forwarded-For (from Caddy)
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if len(parts) > 0 {
			return strings.TrimSpace(parts[0])
		}
	}

	// Check X-Real-IP
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}

	// Fall back to RemoteAddr
	addr := r.RemoteAddr
	if idx := strings.LastIndex(addr, ":"); idx != -1 {
		return addr[:idx]
	}
	return addr
}
