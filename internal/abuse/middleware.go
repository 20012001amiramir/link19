package abuse

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"redirectpro/internal/security"
)

// Middleware provides HTTP middleware for abuse protection
type Middleware struct {
	pipeline  *Pipeline
	turnstile *security.TurnstileVerifier
	nonce     *security.NonceManager
}

// MiddlewareConfig holds configuration for the abuse middleware
type MiddlewareConfig struct {
	Pipeline          *Pipeline
	TurnstileVerifier *security.TurnstileVerifier
	NonceManager      *security.NonceManager
}

// NewMiddleware creates a new abuse protection middleware
func NewMiddleware(cfg MiddlewareConfig) *Middleware {
	return &Middleware{
		pipeline:  cfg.Pipeline,
		turnstile: cfg.TurnstileVerifier,
		nonce:     cfg.NonceManager,
	}
}

// RequireTurnstile is middleware that requires Turnstile verification
func (m *Middleware) RequireTurnstile(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip if Turnstile is not configured
		if m.turnstile == nil || !m.turnstile.IsEnabled() {
			next.ServeHTTP(w, r)
			return
		}

		// Get Turnstile token from request
		token := r.Header.Get("CF-Turnstile-Response")
		if token == "" {
			token = r.FormValue("cf-turnstile-response")
		}

		if token == "" {
			http.Error(w, "Turnstile verification required", http.StatusForbidden)
			return
		}

		// Get client IP
		clientIP := getClientIP(r)

		// Verify token
		if err := m.turnstile.Verify(r.Context(), token, clientIP); err != nil {
			http.Error(w, "Turnstile verification failed", http.StatusForbidden)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequireNonce is middleware that requires HMAC nonce verification
func (m *Middleware) RequireNonce(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip if nonce manager is not configured
		if m.nonce == nil {
			next.ServeHTTP(w, r)
			return
		}

		// Get nonce from request
		nonce := r.Header.Get("X-Link19-Nonce")
		if nonce == "" {
			nonce = r.FormValue("nonce")
		}

		// Get signature
		signature := r.Header.Get("X-Link19-Signature")
		if signature == "" {
			signature = r.FormValue("signature")
		}

		// Get fingerprint (from cookie or header)
		fingerprint := r.Header.Get("X-Link19-Fingerprint")
		if fingerprint == "" {
			if cookie, err := r.Cookie("link19_fp"); err == nil {
				fingerprint = cookie.Value
			}
		}

		if nonce == "" || signature == "" {
			http.Error(w, "Nonce and signature required", http.StatusForbidden)
			return
		}

		// Get the URL being shortened (payload for signature)
		payload := r.FormValue("url")
		if payload == "" {
			// Try to parse JSON body
			var body struct {
				URL string `json:"url"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
				payload = body.URL
			}
		}

		// Validate nonce with client secret
		if fingerprint != "" {
			if err := m.nonce.ValidateWithClientSecret(r.Context(), nonce, payload, signature, fingerprint); err != nil {
				http.Error(w, "Invalid nonce or signature", http.StatusForbidden)
				return
			}
		} else {
			if err := m.nonce.ValidateNonce(r.Context(), nonce, payload, signature); err != nil {
				http.Error(w, "Invalid nonce or signature", http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// NonceEndpoint handles nonce generation requests
func (m *Middleware) NonceEndpoint(w http.ResponseWriter, r *http.Request) {
	if m.nonce == nil {
		http.Error(w, "Nonce service not configured", http.StatusServiceUnavailable)
		return
	}

	nonce, err := m.nonce.GenerateNonce(r.Context())
	if err != nil {
		http.Error(w, "Failed to generate nonce", http.StatusInternalServerError)
		return
	}

	// Get or create fingerprint
	fingerprint := r.Header.Get("X-Link19-Fingerprint")
	if fingerprint == "" {
		if cookie, err := r.Cookie("link19_fp"); err == nil {
			fingerprint = cookie.Value
		}
	}

	response := map[string]interface{}{
		"nonce":      nonce.Value,
		"expires_at": nonce.ExpiresAt,
	}

	// Include client secret if fingerprint is provided
	if fingerprint != "" {
		response["client_secret"] = m.nonce.GetClientSecret(fingerprint)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// CheckURL is middleware that checks URLs against the abuse pipeline
func (m *Middleware) CheckURL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.pipeline == nil {
			next.ServeHTTP(w, r)
			return
		}

		// Extract URL from request
		var url string
		if r.Method == "POST" {
			// Try form value first
			url = r.FormValue("url")
			if url == "" {
				// Read body and restore it for downstream handlers
				bodyBytes, err := io.ReadAll(r.Body)
				if err == nil && len(bodyBytes) > 0 {
					// Restore body for next handler
					r.Body = io.NopCloser(bytes.NewReader(bodyBytes))

					// Try to parse JSON
					var body struct {
						URL     string `json:"url"`
						LongURL string `json:"long_url"`
					}
					if json.Unmarshal(bodyBytes, &body) == nil {
						url = body.URL
						if url == "" {
							url = body.LongURL
						}
					}
				}
			}
		}

		if url == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Check URL
		result, err := m.pipeline.CheckURL(r.Context(), url)
		if err != nil {
			// Log error but don't block (graceful degradation)
			next.ServeHTTP(w, r)
			return
		}

		// Store result in context for downstream handlers
		ctx := context.WithValue(r.Context(), "abuse_check_result", result)
		r = r.WithContext(ctx)

		if result.Blocked {
			http.Error(w, "URL blocked: "+result.Reason, http.StatusBadRequest)
			return
		}

		if result.Quarantine {
			// Could add quarantine handling here
			// For now, let it through with a warning
		}

		next.ServeHTTP(w, r)
	})
}

// StatusEndpoint returns the status of the abuse detection system
func (m *Middleware) StatusEndpoint(w http.ResponseWriter, r *http.Request) {
	if m.pipeline == nil {
		http.Error(w, "Abuse pipeline not configured", http.StatusServiceUnavailable)
		return
	}

	status := m.pipeline.GetStatus()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

// getClientIP extracts the client IP from the request
func getClientIP(r *http.Request) string {
	// Check CF-Connecting-IP first (Cloudflare)
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}

	// Check X-Forwarded-For
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// Take the first IP (client IP)
		if idx := len(xff); idx > 0 {
			ips := xff
			if comma := findFirstComma(xff); comma > 0 {
				ips = xff[:comma]
			}
			return trimSpace(ips)
		}
	}

	// Check X-Real-IP
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}

	// Fall back to RemoteAddr
	return r.RemoteAddr
}

func findFirstComma(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			return i
		}
	}
	return -1
}

func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
