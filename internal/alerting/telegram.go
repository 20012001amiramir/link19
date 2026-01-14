package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// AlertType represents different types of alerts
type AlertType string

const (
	AlertSourceDown    AlertType = "source_down"    // Blocklist source unavailable
	AlertSourceStale   AlertType = "source_stale"   // Blocklist data is stale
	AlertHighBlockRate AlertType = "high_block_rate" // Unusual number of blocks
	AlertEnumeration   AlertType = "enumeration"    // Potential alias enumeration attack
	AlertNewReport     AlertType = "new_report"     // New abuse report submitted
	AlertSLABreach     AlertType = "sla_breach"     // Appeal SLA breached
	AlertSecurityEvent AlertType = "security"       // Security-related event
)

// Alert represents an alert to be sent
type Alert struct {
	Type      AlertType
	Message   string
	Severity  string // "info", "warning", "critical"
	Timestamp time.Time
	Metadata  map[string]string
}

// TelegramAlerter sends alerts to a Telegram channel
type TelegramAlerter struct {
	botToken   string
	channelID  string // Can be @channel_name or numeric chat_id
	httpClient *http.Client
	redis      *redis.Client // For deduplication

	// Rate limiting
	mu           sync.Mutex
	alertCounts  map[AlertType]int
	lastReset    time.Time
	maxPerHour   int
	dedupMinutes int
}

// TelegramAlerterConfig holds configuration for the alerter
type TelegramAlerterConfig struct {
	BotToken     string        // Telegram bot token
	ChannelID    string        // Channel or chat ID to send alerts to
	Redis        *redis.Client // Optional: for deduplication across instances
	MaxPerHour   int           // Max alerts per type per hour (0 = unlimited)
	DedupMinutes int           // Minutes to deduplicate same alert type
}

// NewTelegramAlerter creates a new Telegram alerter
func NewTelegramAlerter(cfg TelegramAlerterConfig) *TelegramAlerter {
	if cfg.MaxPerHour == 0 {
		cfg.MaxPerHour = 10
	}
	if cfg.DedupMinutes == 0 {
		cfg.DedupMinutes = 5
	}

	return &TelegramAlerter{
		botToken:     cfg.BotToken,
		channelID:    cfg.ChannelID,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		redis:        cfg.Redis,
		alertCounts:  make(map[AlertType]int),
		lastReset:    time.Now(),
		maxPerHour:   cfg.MaxPerHour,
		dedupMinutes: cfg.DedupMinutes,
	}
}

// IsEnabled returns true if alerter is properly configured
func (a *TelegramAlerter) IsEnabled() bool {
	return a.botToken != "" && a.channelID != ""
}

// Send sends an alert to Telegram
func (a *TelegramAlerter) Send(ctx context.Context, alertType AlertType, message string) error {
	return a.SendWithSeverity(ctx, alertType, message, "warning")
}

// SendWithSeverity sends an alert with specific severity
func (a *TelegramAlerter) SendWithSeverity(ctx context.Context, alertType AlertType, message string, severity string) error {
	if !a.IsEnabled() {
		log.Printf("[Alerter] Alert not sent (not configured): [%s] %s", alertType, message)
		return nil
	}

	// Check deduplication
	if a.isDuplicate(ctx, alertType) {
		log.Printf("[Alerter] Alert deduplicated: [%s]", alertType)
		return nil
	}

	// Check rate limiting
	if a.isRateLimited(alertType) {
		log.Printf("[Alerter] Alert rate limited: [%s]", alertType)
		return nil
	}

	// Format message
	text := formatAlertMessage(alertType, message, severity)

	// Send to Telegram
	if err := a.sendTelegram(ctx, text); err != nil {
		log.Printf("[Alerter] Failed to send alert: %v", err)
		return err
	}

	// Mark as sent for deduplication
	a.markSent(ctx, alertType)

	log.Printf("[Alerter] Alert sent: [%s] %s", alertType, message)
	return nil
}

// SendAlert sends a structured alert
func (a *TelegramAlerter) SendAlert(ctx context.Context, alert Alert) error {
	if alert.Timestamp.IsZero() {
		alert.Timestamp = time.Now()
	}
	if alert.Severity == "" {
		alert.Severity = "warning"
	}

	// Build message with metadata
	message := alert.Message
	if len(alert.Metadata) > 0 {
		message += "\n\n*Details:*"
		for k, v := range alert.Metadata {
			message += fmt.Sprintf("\n• %s: `%s`", k, v)
		}
	}

	return a.SendWithSeverity(ctx, alert.Type, message, alert.Severity)
}

// formatAlertMessage formats alert for Telegram (MarkdownV2)
func formatAlertMessage(alertType AlertType, message, severity string) string {
	var icon string
	switch severity {
	case "critical":
		icon = "🚨"
	case "warning":
		icon = "⚠️"
	case "info":
		icon = "ℹ️"
	default:
		icon = "📢"
	}

	// Get alert type label
	var typeLabel string
	switch alertType {
	case AlertSourceDown:
		typeLabel = "Source Down"
	case AlertSourceStale:
		typeLabel = "Source Stale"
	case AlertHighBlockRate:
		typeLabel = "High Block Rate"
	case AlertEnumeration:
		typeLabel = "Enumeration Attack"
	case AlertNewReport:
		typeLabel = "New Report"
	case AlertSLABreach:
		typeLabel = "SLA Breach"
	case AlertSecurityEvent:
		typeLabel = "Security Event"
	default:
		typeLabel = string(alertType)
	}

	// Format message (escape special chars for Markdown)
	timestamp := time.Now().Format("15:04:05 MST")

	return fmt.Sprintf("%s *%s*\n\n%s\n\n_Time: %s_", icon, typeLabel, message, timestamp)
}

// sendTelegram sends message via Telegram Bot API
func (a *TelegramAlerter) sendTelegram(ctx context.Context, text string) error {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", a.botToken)

	payload := map[string]interface{}{
		"chat_id":    a.channelID,
		"text":       text,
		"parse_mode": "Markdown",
	}

	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonPayload))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram API returned status %d", resp.StatusCode)
	}

	return nil
}

// isDuplicate checks if same alert type was recently sent
func (a *TelegramAlerter) isDuplicate(ctx context.Context, alertType AlertType) bool {
	if a.redis != nil {
		key := fmt.Sprintf("alert:dedup:%s", alertType)
		exists, err := a.redis.Exists(ctx, key).Result()
		if err == nil && exists > 0 {
			return true
		}
	}
	return false
}

// markSent marks alert type as sent for deduplication
func (a *TelegramAlerter) markSent(ctx context.Context, alertType AlertType) {
	if a.redis != nil {
		key := fmt.Sprintf("alert:dedup:%s", alertType)
		a.redis.Set(ctx, key, "1", time.Duration(a.dedupMinutes)*time.Minute)
	}

	a.mu.Lock()
	a.alertCounts[alertType]++
	a.mu.Unlock()
}

// isRateLimited checks if alert type has exceeded rate limit
func (a *TelegramAlerter) isRateLimited(alertType AlertType) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	// Reset counts every hour
	if time.Since(a.lastReset) > time.Hour {
		a.alertCounts = make(map[AlertType]int)
		a.lastReset = time.Now()
	}

	return a.alertCounts[alertType] >= a.maxPerHour
}

// AlertSourceHealth sends alert if any source is unhealthy
func (a *TelegramAlerter) AlertSourceHealth(ctx context.Context, sourceName string, isStale bool, staleMinutes int) {
	if isStale {
		a.Send(ctx, AlertSourceStale,
			fmt.Sprintf("Source `%s` is stale (last update %d minutes ago)", sourceName, staleMinutes))
	}
}

// AlertHighBlocks sends alert when block rate is abnormally high
func (a *TelegramAlerter) AlertHighBlocks(ctx context.Context, blocksPerHour int, threshold int) {
	if blocksPerHour > threshold {
		a.SendWithSeverity(ctx, AlertHighBlockRate,
			fmt.Sprintf("High block rate detected: %d blocks/hour (threshold: %d)", blocksPerHour, threshold),
			"critical")
	}
}

// AlertEnumerationAttempt sends alert for potential enumeration attack
func (a *TelegramAlerter) AlertEnumerationAttempt(ctx context.Context, ipHash string, count404 int) {
	a.SendWithSeverity(ctx, AlertEnumeration,
		fmt.Sprintf("Potential alias enumeration attack\nIP: `%s`\n404 count: %d", ipHash, count404),
		"warning")
}

// AlertAbuseReport sends alert for new abuse report
func (a *TelegramAlerter) AlertAbuseReport(ctx context.Context, shortCode, reason string) {
	a.Send(ctx, AlertNewReport,
		fmt.Sprintf("New abuse report received\nCode: `%s`\nReason: %s", shortCode, reason))
}
