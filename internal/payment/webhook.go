package payment

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// WebhookHandler handles payment webhooks
type WebhookHandler struct {
	provider Provider
	postgres *storage.PostgresDB
	redis    *storage.RedisClient
	logger   *logger.Logger
}

// NewWebhookHandler creates a new webhook handler
func NewWebhookHandler(provider Provider, postgres *storage.PostgresDB, redis *storage.RedisClient) *WebhookHandler {
	return &WebhookHandler{
		provider: provider,
		postgres: postgres,
		redis:    redis,
		logger:   logger.New("webhook"),
	}
}

// Handle handles payment webhook
func (w *WebhookHandler) Handle(rw http.ResponseWriter, r *http.Request) {
	// Read body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.logger.Error("Failed to read webhook body: %v", err)
		http.Error(rw, "Bad request", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// Get signature from header
	signature := r.Header.Get("X-Webhook-Signature")

	// Verify webhook
	event, err := w.provider.VerifyWebhook(body, signature)
	if err != nil {
		w.logger.Error("Failed to verify webhook: %v", err)
		http.Error(rw, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Process event
	if err := w.processEvent(event); err != nil {
		w.logger.Error("Failed to process webhook event: %v", err)
		http.Error(rw, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Return success
	rw.WriteHeader(http.StatusOK)
	json.NewEncoder(rw).Encode(map[string]string{"status": "ok"})
}

// processEvent processes payment event
func (w *WebhookHandler) processEvent(event *WebhookEvent) error {
	switch event.Status {
	case "succeeded", "completed":
		return w.handleSuccessfulPayment(event)
	case "failed", "canceled":
		return w.handleFailedPayment(event)
	default:
		w.logger.Warn("Unknown payment status: %s", event.Status)
		return nil
	}
}

// handleSuccessfulPayment handles successful payment
func (w *WebhookHandler) handleSuccessfulPayment(event *WebhookEvent) error {
	w.logger.Info("Processing successful payment for user %d", event.UserID)

	// Determine subscription type based on amount
	var subType string
	var duration time.Duration

	if event.Amount >= 190 {
		subType = "yearly"
		duration = PaymentTypeYearly.GetDuration()
	} else {
		subType = "monthly"
		duration = PaymentTypeMonthly.GetDuration()
	}

	// Update user subscription
	until := time.Now().Add(duration)
	if err := w.postgres.UpdateSubscription(event.UserID, subType, until); err != nil {
		return err
	}

	// Invalidate cache
	_ = w.redis.CacheUserSubscription(event.UserID, true, time.Hour)

	w.logger.Info("Subscription updated for user %d until %s", event.UserID, until.Format("2006-01-02"))
	return nil
}

// handleFailedPayment handles failed payment
func (w *WebhookHandler) handleFailedPayment(event *WebhookEvent) error {
	w.logger.Warn("Payment failed for user %d: %s", event.UserID, event.PaymentID)
	// Could send notification to user via bot
	return nil
}
