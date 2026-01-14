package security

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TurnstileVerifier handles Cloudflare Turnstile CAPTCHA verification
type TurnstileVerifier struct {
	secretKey string
	client    *http.Client
}

// TurnstileResponse represents the response from Cloudflare's Turnstile API
type TurnstileResponse struct {
	Success     bool     `json:"success"`
	ChallengeTS string   `json:"challenge_ts"`
	Hostname    string   `json:"hostname"`
	ErrorCodes  []string `json:"error-codes"`
	Action      string   `json:"action"`
	CData       string   `json:"cdata"`
}

// Cloudflare Turnstile verification endpoint
const turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// NewTurnstileVerifier creates a new Turnstile verifier
func NewTurnstileVerifier(secretKey string) *TurnstileVerifier {
	return &TurnstileVerifier{
		secretKey: secretKey,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// Verify verifies a Turnstile token
// Returns nil if valid, error if invalid or verification failed
func (t *TurnstileVerifier) Verify(ctx context.Context, token, remoteIP string) error {
	if token == "" {
		return fmt.Errorf("turnstile token is required")
	}

	// Prepare form data
	formData := url.Values{}
	formData.Set("secret", t.secretKey)
	formData.Set("response", token)
	if remoteIP != "" {
		formData.Set("remoteip", remoteIP)
	}

	// Create request
	req, err := http.NewRequestWithContext(ctx, "POST", turnstileVerifyURL, strings.NewReader(formData.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create turnstile request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// Execute request
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to verify turnstile: %w", err)
	}
	defer resp.Body.Close()

	// Parse response
	var result TurnstileResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("failed to parse turnstile response: %w", err)
	}

	// Check result
	if !result.Success {
		if len(result.ErrorCodes) > 0 {
			return fmt.Errorf("turnstile verification failed: %s", strings.Join(result.ErrorCodes, ", "))
		}
		return fmt.Errorf("turnstile verification failed")
	}

	return nil
}

// VerifyWithAction verifies a Turnstile token and checks the action matches
func (t *TurnstileVerifier) VerifyWithAction(ctx context.Context, token, remoteIP, expectedAction string) error {
	if token == "" {
		return fmt.Errorf("turnstile token is required")
	}

	// Prepare form data
	formData := url.Values{}
	formData.Set("secret", t.secretKey)
	formData.Set("response", token)
	if remoteIP != "" {
		formData.Set("remoteip", remoteIP)
	}

	// Create request
	req, err := http.NewRequestWithContext(ctx, "POST", turnstileVerifyURL, strings.NewReader(formData.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create turnstile request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// Execute request
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to verify turnstile: %w", err)
	}
	defer resp.Body.Close()

	// Parse response
	var result TurnstileResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("failed to parse turnstile response: %w", err)
	}

	// Check result
	if !result.Success {
		if len(result.ErrorCodes) > 0 {
			return fmt.Errorf("turnstile verification failed: %s", strings.Join(result.ErrorCodes, ", "))
		}
		return fmt.Errorf("turnstile verification failed")
	}

	// Verify action if specified
	if expectedAction != "" && result.Action != expectedAction {
		return fmt.Errorf("turnstile action mismatch: expected %s, got %s", expectedAction, result.Action)
	}

	return nil
}

// IsEnabled returns true if Turnstile is configured
func (t *TurnstileVerifier) IsEnabled() bool {
	return t.secretKey != ""
}
