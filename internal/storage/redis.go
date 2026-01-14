package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisClient wraps Redis connection
type RedisClient struct {
	client *redis.Client
	ctx    context.Context
}

// NewRedisClient creates a new Redis connection
func NewRedisClient(addr, password string) (*RedisClient, error) {
	ctx := context.Background()

	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           0,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     10,
		MinIdleConns: 5,
	})

	// Test connection
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to connect to Redis: %w", err)
	}

	return &RedisClient{
		client: client,
		ctx:    ctx,
	}, nil
}

// Close closes the Redis connection
func (r *RedisClient) Close() error {
	return r.client.Close()
}

// LinkCache represents cached link data
type LinkCache struct {
	LongURL         string           `json:"long_url"`
	UserID          int64            `json:"user_id"`
	SmartLinkConfig *SmartLinkConfig `json:"smart_link_config,omitempty"`
}

// SetLink caches a link in Redis
func (r *RedisClient) SetLink(shortCode string, link *LinkCache) error {
	key := fmt.Sprintf("link:%s", shortCode)
	data, err := json.Marshal(link)
	if err != nil {
		return err
	}

	// No expiration - links are permanent while subscription is active
	return r.client.Set(r.ctx, key, data, 0).Err()
}

// GetLink retrieves a cached link from Redis
func (r *RedisClient) GetLink(shortCode string) (*LinkCache, error) {
	key := fmt.Sprintf("link:%s", shortCode)
	data, err := r.client.Get(r.ctx, key).Result()
	if err == redis.Nil {
		return nil, nil // Cache miss
	}
	if err != nil {
		return nil, err
	}

	var link LinkCache
	if err := json.Unmarshal([]byte(data), &link); err != nil {
		return nil, err
	}

	return &link, nil
}

// DeleteLink removes a link from cache
func (r *RedisClient) DeleteLink(shortCode string) error {
	key := fmt.Sprintf("link:%s", shortCode)
	return r.client.Del(r.ctx, key).Err()
}

// IncrementClickCounter increments click counter for analytics
func (r *RedisClient) IncrementClickCounter(shortCode string) error {
	key := fmt.Sprintf("clicks:%s", shortCode)
	return r.client.Incr(r.ctx, key).Err()
}

// GetClickCount retrieves click count from Redis
func (r *RedisClient) GetClickCount(shortCode string) (int64, error) {
	key := fmt.Sprintf("clicks:%s", shortCode)
	count, err := r.client.Get(r.ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return count, err
}

// GetRawClickCount retrieves raw (total) click count from Redis
func (r *RedisClient) GetRawClickCount(shortCode string) (int64, error) {
	key := fmt.Sprintf("clicks_raw:%s", shortCode)
	count, err := r.client.Get(r.ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return count, err
}

// ResetClickCount resets click counter (used after syncing to PostgreSQL)
func (r *RedisClient) ResetClickCount(shortCode string) error {
	key := fmt.Sprintf("clicks:%s", shortCode)
	return r.client.Del(r.ctx, key).Err()
}

// SetShortCodeUsed marks a short code as used (for collision prevention)
func (r *RedisClient) SetShortCodeUsed(shortCode string) error {
	key := fmt.Sprintf("used:%s", shortCode)
	return r.client.Set(r.ctx, key, "1", 24*time.Hour).Err()
}

// IsShortCodeUsed checks if a short code is already used
func (r *RedisClient) IsShortCodeUsed(shortCode string) (bool, error) {
	key := fmt.Sprintf("used:%s", shortCode)
	exists, err := r.client.Exists(r.ctx, key).Result()
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

// CacheUserSubscription caches user subscription status
func (r *RedisClient) CacheUserSubscription(telegramID int64, isSubscribed bool, ttl time.Duration) error {
	key := fmt.Sprintf("sub:%d", telegramID)
	val := "0"
	if isSubscribed {
		val = "1"
	}
	return r.client.Set(r.ctx, key, val, ttl).Err()
}

// GetUserSubscription retrieves cached subscription status
func (r *RedisClient) GetUserSubscription(telegramID int64) (*bool, error) {
	key := fmt.Sprintf("sub:%d", telegramID)
	val, err := r.client.Get(r.ctx, key).Result()
	if err == redis.Nil {
		return nil, nil // Cache miss
	}
	if err != nil {
		return nil, err
	}
	isSubscribed := val == "1"
	return &isSubscribed, nil
}

// Ping checks if Redis is alive
func (r *RedisClient) Ping() error {
	return r.client.Ping(r.ctx).Err()
}

// GetClient returns the underlying Redis client for middleware use
func (r *RedisClient) GetClient() *redis.Client {
	return r.client
}

// SafeBrowsingResult represents cached Safe Browsing check result
type SafeBrowsingResult struct {
	IsSafe    bool   `json:"is_safe"`
	Threat    string `json:"threat,omitempty"`
	CheckedAt string `json:"checked_at"`
}

// GetSafeBrowsingCache retrieves cached Safe Browsing check result
func (r *RedisClient) GetSafeBrowsingCache(url string) (*SafeBrowsingResult, error) {
	key := fmt.Sprintf("safebrowsing:%s", url)
	data, err := r.client.Get(r.ctx, key).Result()
	if err == redis.Nil {
		return nil, nil // Cache miss
	}
	if err != nil {
		return nil, err
	}

	var result SafeBrowsingResult
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// SetSafeBrowsingCache caches Safe Browsing check result for 24 hours
func (r *RedisClient) SetSafeBrowsingCache(url string, isSafe bool, threat string) error {
	key := fmt.Sprintf("safebrowsing:%s", url)

	result := SafeBrowsingResult{
		IsSafe:    isSafe,
		Threat:    threat,
		CheckedAt: time.Now().Format(time.RFC3339),
	}

	data, err := json.Marshal(result)
	if err != nil {
		return err
	}

	// Cache for 24 hours
	return r.client.Set(r.ctx, key, data, 24*time.Hour).Err()
}
