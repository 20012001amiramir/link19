package bot

import (
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"redirectpro/internal/storage"
)

// Middleware provides bot middleware functions
type Middleware struct {
	bot *Bot
}

// NewMiddleware creates new middleware
func NewMiddleware(bot *Bot) *Middleware {
	return &Middleware{bot: bot}
}

// RateLimiter implements rate limiting per user
type RateLimiter struct {
	lastRequest map[int64]time.Time
	interval    time.Duration
}

// NewRateLimiter creates a new rate limiter
func NewRateLimiter(interval time.Duration) *RateLimiter {
	return &RateLimiter{
		lastRequest: make(map[int64]time.Time),
		interval:    interval,
	}
}

// Check checks if request is allowed
func (r *RateLimiter) Check(userID int64) bool {
	now := time.Now()
	last, exists := r.lastRequest[userID]

	if !exists || now.Sub(last) >= r.interval {
		r.lastRequest[userID] = now
		return true
	}

	return false
}

// LogMessage logs incoming messages
func (m *Middleware) LogMessage(message *tgbotapi.Message) {
	m.bot.logger.Info(
		"Message from @%s (ID: %d): %s",
		message.From.UserName,
		message.From.ID,
		message.Text,
	)
}

// CheckSubscription checks if user has active subscription
func (m *Middleware) CheckSubscription(userID int64) (bool, error) {
	// Try cache first
	cached, err := m.bot.redis.GetUserSubscription(userID)
	if err == nil && cached != nil {
		return *cached, nil
	}

	// Query database
	user, err := m.bot.postgres.GetUser(userID)
	if err != nil {
		return false, err
	}

	if user == nil {
		return false, nil
	}

	isSubscribed := user.IsSubscribed()

	// Cache result for 1 hour
	_ = m.bot.redis.CacheUserSubscription(userID, isSubscribed, time.Hour)

	return isSubscribed, nil
}

// EnsureUser ensures user exists in database
func (m *Middleware) EnsureUser(message *tgbotapi.Message) error {
	user, err := m.bot.postgres.GetUser(message.From.ID)
	if err != nil {
		return err
	}

	if user == nil {
		newUser := &storage.User{
			TelegramID:       message.From.ID,
			Username:         message.From.UserName,
			SubscriptionType: "free",
		}
		return m.bot.postgres.CreateUser(newUser)
	}

	return nil
}
