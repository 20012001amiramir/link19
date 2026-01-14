package middleware

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
	"redirectpro/internal/apperror"
	"redirectpro/internal/response"
)

// RateLimiter provides Redis-based rate limiting
type RateLimiter struct {
	redis *redis.Client
	ctx   context.Context
}

// NewRateLimiter creates a new Redis-based rate limiter
func NewRateLimiter(redisClient *redis.Client) *RateLimiter {
	return &RateLimiter{
		redis: redisClient,
		ctx:   context.Background(),
	}
}

// RateLimitConfig holds rate limiting configuration
type RateLimitConfig struct {
	Limit   int                                // Max requests allowed
	Window  time.Duration                      // Time window for the limit
	KeyFunc func(*http.Request) string         // Function to extract key from request
}

// Middleware returns a rate limiting middleware
func (rl *RateLimiter) Middleware(config RateLimitConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := config.KeyFunc(r)
			redisKey := fmt.Sprintf("ratelimit:%s", key)

			// Get current count from Redis
			count, err := rl.redis.Get(rl.ctx, redisKey).Int()
			if err != nil && err != redis.Nil {
				// If Redis is down, allow request (fail open)
				next.ServeHTTP(w, r)
				return
			}

			// Check if limit exceeded
			if count >= config.Limit {
				w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", config.Limit))
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("Retry-After", fmt.Sprintf("%d", int(config.Window.Seconds())))
				response.Error(w, apperror.RateLimited())
				return
			}

			// Increment counter atomically
			pipe := rl.redis.Pipeline()
			pipe.Incr(rl.ctx, redisKey)
			pipe.Expire(rl.ctx, redisKey, config.Window)
			_, err = pipe.Exec(rl.ctx)
			if err != nil {
				// If Redis fails, log but allow request (fail open)
				next.ServeHTTP(w, r)
				return
			}

			// Set rate limit headers
			w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", config.Limit))
			w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", config.Limit-count-1))

			next.ServeHTTP(w, r)
		})
	}
}

// GetClientIP extracts real client IP from request
// Checks Cloudflare, nginx headers, then falls back to RemoteAddr
func GetClientIP(r *http.Request) string {
	// Check CF-Connecting-IP header (Cloudflare)
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}

	// Check X-Real-IP header (nginx)
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}

	// Check X-Forwarded-For header
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		// Get first IP in chain
		if ip, _, err := net.SplitHostPort(forwarded); err == nil {
			return ip
		}
		return forwarded
	}

	// Fallback to RemoteAddr
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}

	return r.RemoteAddr
}
