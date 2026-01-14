package security

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// NonceManager handles HMAC nonce generation and validation
// This provides additional protection against replay attacks and scripted abuse
type NonceManager struct {
	secretKey []byte
	redis     *redis.Client
	ttl       time.Duration
}

// Nonce represents a nonce with its expiration
type Nonce struct {
	Value     string    `json:"nonce"`
	ExpiresAt time.Time `json:"expires_at"`
}

// NonceConfig holds configuration for the nonce manager
type NonceConfig struct {
	SecretKey string        // Secret key for HMAC signatures
	TTL       time.Duration // Time-to-live for nonces (default 5 minutes)
}

// NewNonceManager creates a new nonce manager
func NewNonceManager(cfg NonceConfig, redisClient *redis.Client) *NonceManager {
	ttl := cfg.TTL
	if ttl == 0 {
		ttl = 5 * time.Minute
	}

	return &NonceManager{
		secretKey: []byte(cfg.SecretKey),
		redis:     redisClient,
		ttl:       ttl,
	}
}

// GenerateNonce creates a new nonce
// Returns the nonce value and its expiration time
func (n *NonceManager) GenerateNonce(ctx context.Context) (*Nonce, error) {
	// Generate random bytes
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("failed to generate random bytes: %w", err)
	}

	// Create nonce value (timestamp + random)
	timestamp := time.Now().UnixNano()
	nonceData := fmt.Sprintf("%d:%s", timestamp, hex.EncodeToString(randomBytes))
	nonceValue := hex.EncodeToString([]byte(nonceData))[:32]

	// Calculate expiration
	expiresAt := time.Now().Add(n.ttl)

	// Store nonce in Redis (to track usage)
	key := n.nonceKey(nonceValue)
	err := n.redis.Set(ctx, key, "pending", n.ttl).Err()
	if err != nil {
		return nil, fmt.Errorf("failed to store nonce: %w", err)
	}

	return &Nonce{
		Value:     nonceValue,
		ExpiresAt: expiresAt,
	}, nil
}

// ValidateNonce validates a nonce and signature
// The nonce is consumed after successful validation (one-time use)
func (n *NonceManager) ValidateNonce(ctx context.Context, nonce, payload, signature string) error {
	if nonce == "" {
		return fmt.Errorf("nonce is required")
	}
	if signature == "" {
		return fmt.Errorf("signature is required")
	}

	// Check if nonce exists and is not used
	key := n.nonceKey(nonce)
	status, err := n.redis.Get(ctx, key).Result()
	if err == redis.Nil {
		return fmt.Errorf("nonce not found or expired")
	}
	if err != nil {
		return fmt.Errorf("failed to check nonce: %w", err)
	}
	if status == "used" {
		return fmt.Errorf("nonce already used")
	}

	// Verify signature
	expectedSig := n.computeSignature(nonce, payload)
	if !hmac.Equal([]byte(signature), []byte(expectedSig)) {
		return fmt.Errorf("invalid signature")
	}

	// Mark nonce as used (atomic operation)
	ok, err := n.redis.SetNX(ctx, key+":used", "1", n.ttl).Result()
	if err != nil {
		return fmt.Errorf("failed to mark nonce as used: %w", err)
	}
	if !ok {
		return fmt.Errorf("nonce already used (race condition)")
	}

	// Update nonce status
	n.redis.Set(ctx, key, "used", n.ttl)

	return nil
}

// ComputeClientSignature computes the signature that the client should send
// This is exposed for documentation/testing purposes
// In production, the client computes this using their client secret
func (n *NonceManager) ComputeClientSignature(nonce, payload, clientSecret string) string {
	// Client signature = HMAC-SHA256(nonce + payload, clientSecret)
	h := hmac.New(sha256.New, []byte(clientSecret))
	h.Write([]byte(nonce + payload))
	return hex.EncodeToString(h.Sum(nil))
}

// computeSignature computes the server-side signature for verification
func (n *NonceManager) computeSignature(nonce, payload string) string {
	h := hmac.New(sha256.New, n.secretKey)
	h.Write([]byte(nonce + payload))
	return hex.EncodeToString(h.Sum(nil))
}

// nonceKey returns the Redis key for a nonce
func (n *NonceManager) nonceKey(nonce string) string {
	return "nonce:" + nonce
}

// CleanupExpired removes expired nonces
// This is called periodically by the background job
func (n *NonceManager) CleanupExpired(ctx context.Context) error {
	// Redis TTL handles cleanup automatically
	return nil
}

// GetClientSecret generates a client-specific secret based on fingerprint
// This is used to derive the secret for a specific client
func (n *NonceManager) GetClientSecret(fingerprint string) string {
	h := hmac.New(sha256.New, n.secretKey)
	h.Write([]byte("client:" + fingerprint))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// ValidateWithClientSecret validates using a client-derived secret
func (n *NonceManager) ValidateWithClientSecret(ctx context.Context, nonce, payload, signature, fingerprint string) error {
	if nonce == "" {
		return fmt.Errorf("nonce is required")
	}
	if signature == "" {
		return fmt.Errorf("signature is required")
	}

	// Check if nonce exists and is not used
	key := n.nonceKey(nonce)
	status, err := n.redis.Get(ctx, key).Result()
	if err == redis.Nil {
		return fmt.Errorf("nonce not found or expired")
	}
	if err != nil {
		return fmt.Errorf("failed to check nonce: %w", err)
	}
	if status == "used" {
		return fmt.Errorf("nonce already used")
	}

	// Get client secret
	clientSecret := n.GetClientSecret(fingerprint)

	// Verify signature using client secret
	expectedSig := n.ComputeClientSignature(nonce, payload, clientSecret)
	if !hmac.Equal([]byte(signature), []byte(expectedSig)) {
		return fmt.Errorf("invalid signature")
	}

	// Mark nonce as used (atomic operation)
	ok, err := n.redis.SetNX(ctx, key+":used", "1", n.ttl).Result()
	if err != nil {
		return fmt.Errorf("failed to mark nonce as used: %w", err)
	}
	if !ok {
		return fmt.Errorf("nonce already used (race condition)")
	}

	// Update nonce status
	n.redis.Set(ctx, key, "used", n.ttl)

	return nil
}
