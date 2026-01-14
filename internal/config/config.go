package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// Config holds all application configuration
type Config struct {
	// Telegram
	TelegramBotToken string

	// Database
	PostgresURL string
	RedisURL    string
	RedisPassword string

	// API
	APIPort string
	Domain  string

	// Payment
	PaymentProvider    string
	PaymentProviderKey string

	// Subscription
	FreeTierLinks        int
	FreeTierClicks       int
	SubscriptionMonthly  int
	SubscriptionYearly   int

	// Telegram Stars (virtual currency)
	StarsMonthly int // Stars for monthly subscription
	StarsYearly  int // Stars for yearly subscription

	// Environment
	Environment string

	// Google Safe Browsing API
	SafeBrowsingAPIKey string

	// Interstitial Page
	InterstitialEnabled   bool
	InterstitialDelay     int
	TelegramBotUsername   string

	// Admin Panel
	AdminPassword string

	// Anti-Abuse System
	TurnstileSiteKey   string
	TurnstileSecretKey string
	NonceSecretKey     string
	PhishTankAPIKey    string

	// Human Challenge (Under Attack Mode)
	ChallengeEnabled   bool
	ChallengeSecretKey string
}

// Load loads configuration from environment variables
func Load() (*Config, error) {
	// Load .env file if exists (ignore error in production)
	_ = godotenv.Load()

	cfg := &Config{
		TelegramBotToken:    getEnv("TELEGRAM_BOT_TOKEN", ""),
		PostgresURL:         getEnv("POSTGRES_URL", "postgres://redirectpro:password@localhost:5432/redirectpro?sslmode=disable"),
		RedisURL:            getEnv("REDIS_URL", "localhost:6379"),
		RedisPassword:       getEnv("REDIS_PASSWORD", ""),
		APIPort:             getEnv("API_PORT", "8080"),
		Domain:              getEnv("DOMAIN", "localhost:8080"),
		PaymentProvider:     getEnv("PAYMENT_PROVIDER", "yookassa"),
		PaymentProviderKey:  getEnv("PAYMENT_PROVIDER_KEY", ""),
		FreeTierLinks:       getEnvInt("FREE_TIER_LINKS", 5),
		FreeTierClicks:      getEnvInt("FREE_TIER_CLICKS", 100),
		SubscriptionMonthly: getEnvInt("SUBSCRIPTION_PRICE_MONTHLY", 19),
		SubscriptionYearly:  getEnvInt("SUBSCRIPTION_PRICE_YEARLY", 190),
		// Telegram Stars
		StarsMonthly: getEnvInt("STARS_MONTHLY", 15),
		StarsYearly:  getEnvInt("STARS_YEARLY", 100),
		Environment:  getEnv("ENV", "development"),
		SafeBrowsingAPIKey:  getEnv("GOOGLE_SAFE_BROWSING_API_KEY", ""),
		// Interstitial
		InterstitialEnabled:   getEnvBool("INTERSTITIAL_ENABLED", true),
		InterstitialDelay:     getEnvInt("INTERSTITIAL_DELAY", 3),
		TelegramBotUsername:   getEnv("TELEGRAM_BOT_USERNAME", "link19_bot"),
		// Admin
		AdminPassword:         getEnv("ADMIN_PASSWORD", ""),
		// Anti-Abuse
		TurnstileSiteKey:      getEnv("TURNSTILE_SITE_KEY", ""),
		TurnstileSecretKey:    getEnv("TURNSTILE_SECRET_KEY", ""),
		NonceSecretKey:        getEnv("NONCE_SECRET_KEY", ""),
		PhishTankAPIKey:       getEnv("PHISHTANK_API_KEY", ""),
		// Human Challenge
		ChallengeEnabled:      getEnvBool("CHALLENGE_ENABLED", false),
		ChallengeSecretKey:    getEnv("CHALLENGE_SECRET_KEY", ""),
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate checks if required configuration is present
func (c *Config) Validate() error {
	if c.TelegramBotToken == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}
	if c.PostgresURL == "" {
		return fmt.Errorf("POSTGRES_URL is required")
	}
	if c.RedisURL == "" {
		return fmt.Errorf("REDIS_URL is required")
	}
	return nil
}

// IsDevelopment returns true if running in development mode
func (c *Config) IsDevelopment() bool {
	return c.Environment == "development"
}

// IsProduction returns true if running in production mode
func (c *Config) IsProduction() bool {
	return c.Environment == "production"
}

// GetBaseURL returns the base URL for short links
func (c *Config) GetBaseURL() string {
	if c.IsDevelopment() {
		return "http://" + c.Domain
	}
	return "https://" + c.Domain
}

// Helper functions

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		return value == "true" || value == "1"
	}
	return defaultValue
}
