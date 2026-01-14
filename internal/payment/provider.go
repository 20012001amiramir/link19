package payment

import (
	"time"
)

// Provider interface for payment providers
type Provider interface {
	CreatePayment(userID int64, amount int, currency string) (*Payment, error)
	VerifyWebhook(payload []byte, signature string) (*WebhookEvent, error)
	GetPaymentStatus(paymentID string) (string, error)
}

// Payment represents a payment transaction
type Payment struct {
	ID          string
	UserID      int64
	Amount      int
	Currency    string
	Status      string
	PaymentURL  string
	ProviderID  string
	CreatedAt   time.Time
}

// WebhookEvent represents a payment webhook event
type WebhookEvent struct {
	PaymentID  string
	UserID     int64
	Status     string
	Amount     int
	Currency   string
	ProviderID string
	EventType  string
}

// PaymentType represents subscription duration
type PaymentType string

const (
	PaymentTypeMonthly PaymentType = "monthly"
	PaymentTypeYearly  PaymentType = "yearly"
)

// GetAmount returns amount for payment type
func (pt PaymentType) GetAmount() int {
	switch pt {
	case PaymentTypeMonthly:
		return 19 // 19 RUB
	case PaymentTypeYearly:
		return 190 // 190 RUB
	default:
		return 0
	}
}

// GetDuration returns duration for payment type
func (pt PaymentType) GetDuration() time.Duration {
	switch pt {
	case PaymentTypeMonthly:
		return 30 * 24 * time.Hour
	case PaymentTypeYearly:
		return 365 * 24 * time.Hour
	default:
		return 0
	}
}
