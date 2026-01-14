package privacy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// IPHasher provides privacy-safe IP hashing with daily rotating salt
// This allows for click deduplication and abuse detection while
// not storing raw IP addresses
type IPHasher struct {
	redis      *redis.Client
	saltPrefix string // Prefix for Redis keys

	// Local cache for performance
	mu         sync.RWMutex
	saltCache  map[string]string // date -> salt
	cacheTime  time.Time
}

// IPHasherConfig holds configuration for IP hasher
type IPHasherConfig struct {
	Redis      *redis.Client
	SaltPrefix string // Optional prefix for Redis keys (default: "privacy:ip_salt")
}

// NewIPHasher creates a new IP hasher
func NewIPHasher(cfg IPHasherConfig) *IPHasher {
	if cfg.SaltPrefix == "" {
		cfg.SaltPrefix = "privacy:ip_salt"
	}

	return &IPHasher{
		redis:      cfg.Redis,
		saltPrefix: cfg.SaltPrefix,
		saltCache:  make(map[string]string),
	}
}

// Hash creates a privacy-safe hash of an IP address
// The hash is deterministic for the same IP within a day,
// but different salts are used each day
func (h *IPHasher) Hash(ip string) string {
	return h.HashWithDate(ip, time.Now())
}

// HashWithDate creates a hash for a specific date
// This is useful for checking yesterday's hash during dedup overlap
func (h *IPHasher) HashWithDate(ip string, date time.Time) string {
	dateStr := date.Format("2006-01-02")
	salt := h.getSalt(dateStr)

	hash := sha256.Sum256([]byte(ip + salt))
	// Return first 16 chars (64 bits) - enough for dedup, not reversible
	return hex.EncodeToString(hash[:])[:16]
}

// HashForDedup returns hashes for both today and yesterday
// This handles the midnight boundary where a click might be
// deduplicated against yesterday's hash
func (h *IPHasher) HashForDedup(ip string) (today string, yesterday string) {
	now := time.Now()
	today = h.HashWithDate(ip, now)
	yesterday = h.HashWithDate(ip, now.Add(-24*time.Hour))
	return
}

// getSalt retrieves or generates salt for a given date
func (h *IPHasher) getSalt(dateStr string) string {
	// Check local cache first
	h.mu.RLock()
	if salt, ok := h.saltCache[dateStr]; ok {
		h.mu.RUnlock()
		return salt
	}
	h.mu.RUnlock()

	// Try to get from Redis
	ctx := context.Background()
	key := fmt.Sprintf("%s:%s", h.saltPrefix, dateStr)

	if h.redis != nil {
		salt, err := h.redis.Get(ctx, key).Result()
		if err == nil && salt != "" {
			h.cacheSalt(dateStr, salt)
			return salt
		}

		if err != redis.Nil {
			log.Printf("[IPHasher] Redis error getting salt: %v", err)
		}
	}

	// Generate new salt
	salt := generateRandomSalt(32)

	// Store in Redis with 48h TTL (overlap for consistency)
	if h.redis != nil {
		err := h.redis.Set(ctx, key, salt, 48*time.Hour).Err()
		if err != nil {
			log.Printf("[IPHasher] Failed to store salt in Redis: %v", err)
		}
	}

	h.cacheSalt(dateStr, salt)
	return salt
}

// cacheSalt stores salt in local cache
func (h *IPHasher) cacheSalt(dateStr, salt string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	// Clean old cache entries (keep last 3 days)
	if len(h.saltCache) > 3 {
		now := time.Now()
		for date := range h.saltCache {
			parsed, err := time.Parse("2006-01-02", date)
			if err == nil && now.Sub(parsed) > 72*time.Hour {
				delete(h.saltCache, date)
			}
		}
	}

	h.saltCache[dateStr] = salt
}

// generateRandomSalt creates a cryptographically secure random salt
func generateRandomSalt(length int) string {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		// Fallback to less secure but still random
		log.Printf("[IPHasher] WARN: crypto/rand failed, using time-based fallback")
		return fmt.Sprintf("fallback-%d-%d", time.Now().UnixNano(), time.Now().UnixNano()%1000000)
	}
	return hex.EncodeToString(bytes)
}

// RotateSalt forces rotation of salt for current date
// This should only be used in emergencies (e.g., salt leaked)
func (h *IPHasher) RotateSalt() error {
	if h.redis == nil {
		return fmt.Errorf("redis not configured")
	}

	ctx := context.Background()
	dateStr := time.Now().Format("2006-01-02")
	key := fmt.Sprintf("%s:%s", h.saltPrefix, dateStr)

	newSalt := generateRandomSalt(32)
	err := h.redis.Set(ctx, key, newSalt, 48*time.Hour).Err()
	if err != nil {
		return fmt.Errorf("failed to store new salt: %w", err)
	}

	h.mu.Lock()
	h.saltCache[dateStr] = newSalt
	h.mu.Unlock()

	log.Printf("[IPHasher] Salt rotated for %s", dateStr)
	return nil
}

// Stats returns statistics about salt rotation
func (h *IPHasher) Stats() map[string]interface{} {
	h.mu.RLock()
	cachedDays := len(h.saltCache)
	h.mu.RUnlock()

	return map[string]interface{}{
		"cached_days":     cachedDays,
		"current_date":    time.Now().Format("2006-01-02"),
		"salt_key_prefix": h.saltPrefix,
	}
}

// CleanupOldSalts removes expired salts from Redis
// This is called automatically by Redis TTL, but can be forced
func (h *IPHasher) CleanupOldSalts(ctx context.Context) error {
	if h.redis == nil {
		return nil
	}

	// Get all salt keys
	pattern := fmt.Sprintf("%s:*", h.saltPrefix)
	keys, err := h.redis.Keys(ctx, pattern).Result()
	if err != nil {
		return fmt.Errorf("failed to list salt keys: %w", err)
	}

	// Check TTL of each key (Redis handles expiration, this is just for logging)
	for _, key := range keys {
		ttl, err := h.redis.TTL(ctx, key).Result()
		if err == nil && ttl < 0 {
			log.Printf("[IPHasher] Key %s has no TTL, setting to 48h", key)
			h.redis.Expire(ctx, key, 48*time.Hour)
		}
	}

	return nil
}
