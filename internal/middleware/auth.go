package middleware

import (
	"crypto/subtle"
	"net/http"
	"os"

	"redirectpro/internal/apperror"
	"redirectpro/internal/response"
)

// APIKeyAuth provides simple API key authentication for internal endpoints
type APIKeyAuth struct {
	apiKey string
}

// NewAPIKeyAuth creates new API key authenticator
// Reads API key from INTERNAL_API_KEY environment variable
func NewAPIKeyAuth() *APIKeyAuth {
	return &APIKeyAuth{
		apiKey: os.Getenv("INTERNAL_API_KEY"),
	}
}

// Middleware returns authentication middleware
// If no API key is configured, allows all requests (backwards compatible)
func (a *APIKeyAuth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip authentication if no API key configured
		if a.apiKey == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Get API key from header or query parameter
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			apiKey = r.URL.Query().Get("api_key")
		}

		// Use constant-time comparison to prevent timing attacks
		if apiKey == "" || subtle.ConstantTimeCompare([]byte(apiKey), []byte(a.apiKey)) != 1 {
			response.Error(w, apperror.Unauthorized())
			return
		}

		next.ServeHTTP(w, r)
	})
}
