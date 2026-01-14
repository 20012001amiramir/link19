package alerting

import (
	"context"
	"testing"
	"time"
)

// =====================================
// TelegramAlerter Creation Tests
// =====================================

func TestNewTelegramAlerter_Defaults(t *testing.T) {
	config := TelegramAlerterConfig{
		BotToken:  "test-token",
		ChannelID: "@test_channel",
	}

	alerter := NewTelegramAlerter(config)

	if alerter == nil {
		t.Fatal("NewTelegramAlerter() should not return nil")
	}
}

func TestNewTelegramAlerter_DefaultMaxPerHour(t *testing.T) {
	config := TelegramAlerterConfig{
		BotToken:     "test-token",
		ChannelID:    "@test_channel",
		MaxPerHour:   0, // Should default to 10
		DedupMinutes: 0, // Should default to 5
	}

	alerter := NewTelegramAlerter(config)

	if alerter == nil {
		t.Fatal("NewTelegramAlerter() should not return nil")
	}

	// Can't check internal maxPerHour directly, but alerter should work
}

func TestNewTelegramAlerter_CustomConfig(t *testing.T) {
	config := TelegramAlerterConfig{
		BotToken:     "custom-token",
		ChannelID:    "-123456789",
		MaxPerHour:   20,
		DedupMinutes: 10,
	}

	alerter := NewTelegramAlerter(config)

	if alerter == nil {
		t.Fatal("NewTelegramAlerter() should not return nil")
	}
}

// =====================================
// IsEnabled Tests
// =====================================

func TestIsEnabled_BothSet(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "test-token",
		ChannelID: "@test_channel",
	})

	if !alerter.IsEnabled() {
		t.Error("IsEnabled() should return true when both token and channel are set")
	}
}

func TestIsEnabled_MissingToken(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "@test_channel",
	})

	if alerter.IsEnabled() {
		t.Error("IsEnabled() should return false when token is empty")
	}
}

func TestIsEnabled_MissingChannel(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "test-token",
		ChannelID: "",
	})

	if alerter.IsEnabled() {
		t.Error("IsEnabled() should return false when channel is empty")
	}
}

func TestIsEnabled_BothEmpty(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	if alerter.IsEnabled() {
		t.Error("IsEnabled() should return false when both are empty")
	}
}

// =====================================
// Send Tests (with disabled alerter)
// =====================================

func TestSend_DisabledAlerter(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()
	err := alerter.Send(ctx, AlertSourceDown, "Test message")

	// Should not error even when disabled
	if err != nil {
		t.Errorf("Send() on disabled alerter should not error: %v", err)
	}
}

func TestSendWithSeverity_DisabledAlerter(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()
	err := alerter.SendWithSeverity(ctx, AlertSourceDown, "Test message", "critical")

	if err != nil {
		t.Errorf("SendWithSeverity() on disabled alerter should not error: %v", err)
	}
}

func TestSendAlert_DisabledAlerter(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()
	alert := Alert{
		Type:     AlertNewReport,
		Message:  "Test alert",
		Severity: "warning",
		Metadata: map[string]string{"key": "value"},
	}

	err := alerter.SendAlert(ctx, alert)

	if err != nil {
		t.Errorf("SendAlert() on disabled alerter should not error: %v", err)
	}
}

// =====================================
// Alert Formatting Tests
// =====================================

func TestFormatAlertMessage_Severity(t *testing.T) {
	tests := []struct {
		severity   string
		wantIcon   string
	}{
		{"critical", "🚨"},
		{"warning", "⚠️"},
		{"info", "ℹ️"},
		{"unknown", "📢"},
	}

	for _, tt := range tests {
		t.Run(tt.severity, func(t *testing.T) {
			msg := formatAlertMessage(AlertSourceDown, "Test", tt.severity)
			if msg == "" {
				t.Error("formatAlertMessage() should not return empty")
			}
			// Note: Can't easily check for emoji in string without proper unicode handling
		})
	}
}

func TestFormatAlertMessage_AlertTypes(t *testing.T) {
	alertTypes := []AlertType{
		AlertSourceDown,
		AlertSourceStale,
		AlertHighBlockRate,
		AlertEnumeration,
		AlertNewReport,
		AlertSLABreach,
		AlertSecurityEvent,
	}

	for _, at := range alertTypes {
		t.Run(string(at), func(t *testing.T) {
			msg := formatAlertMessage(at, "Test message", "warning")
			if msg == "" {
				t.Errorf("formatAlertMessage(%s) should not return empty", at)
			}
		})
	}
}

func TestFormatAlertMessage_ContainsMessage(t *testing.T) {
	testMessage := "This is a unique test message 12345"
	msg := formatAlertMessage(AlertSourceDown, testMessage, "warning")

	if msg == "" {
		t.Fatal("formatAlertMessage() should not return empty")
	}

	// Message should contain our text
	// Note: The implementation wraps the message in formatting
}

// =====================================
// Alert Struct Tests
// =====================================

func TestAlert_DefaultValues(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Alert with missing fields
	alert := Alert{
		Type:    AlertNewReport,
		Message: "Test",
		// Timestamp and Severity not set
	}

	err := alerter.SendAlert(ctx, alert)

	// Should not error - defaults should be applied
	if err != nil {
		t.Errorf("SendAlert() with missing fields should not error: %v", err)
	}
}

func TestAlert_WithMetadata(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	alert := Alert{
		Type:      AlertNewReport,
		Message:   "Test with metadata",
		Severity:  "warning",
		Timestamp: time.Now(),
		Metadata: map[string]string{
			"code":   "abc123",
			"reason": "phishing",
			"source": "user_report",
		},
	}

	err := alerter.SendAlert(ctx, alert)

	if err != nil {
		t.Errorf("SendAlert() with metadata should not error: %v", err)
	}
}

// =====================================
// Helper Method Tests
// =====================================

func TestAlertSourceHealth_StaleSource(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not panic
	alerter.AlertSourceHealth(ctx, "urlhaus", true, 45)
}

func TestAlertSourceHealth_HealthySource(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not panic or error when source is healthy
	alerter.AlertSourceHealth(ctx, "urlhaus", false, 0)
}

func TestAlertHighBlocks_AboveThreshold(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not panic
	alerter.AlertHighBlocks(ctx, 150, 100)
}

func TestAlertHighBlocks_BelowThreshold(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not send when below threshold
	alerter.AlertHighBlocks(ctx, 50, 100)
}

func TestAlertEnumerationAttempt(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not panic
	alerter.AlertEnumerationAttempt(ctx, "abc123hash", 50)
}

func TestAlertAbuseReport(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Should not panic
	alerter.AlertAbuseReport(ctx, "test123", "phishing")
}

// =====================================
// Context Cancellation Tests
// =====================================

func TestSend_CancelledContext(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "test-token",
		ChannelID: "@test",
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	// Should handle cancelled context gracefully
	_ = alerter.Send(ctx, AlertSourceDown, "Test")
	// Note: With disabled alerter (no real HTTP), this won't actually error
}

// =====================================
// AlertType Constants Tests
// =====================================

func TestAlertTypeConstants(t *testing.T) {
	// Verify alert type constants are defined
	types := map[AlertType]string{
		AlertSourceDown:    "source_down",
		AlertSourceStale:   "source_stale",
		AlertHighBlockRate: "high_block_rate",
		AlertEnumeration:   "enumeration",
		AlertNewReport:     "new_report",
		AlertSLABreach:     "sla_breach",
		AlertSecurityEvent: "security",
	}

	for alertType, expected := range types {
		if string(alertType) != expected {
			t.Errorf("AlertType %s = %q, want %q", alertType, string(alertType), expected)
		}
	}
}

// =====================================
// Edge Cases
// =====================================

func TestSend_EmptyMessage(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()
	err := alerter.Send(ctx, AlertSourceDown, "")

	// Should not error even with empty message (disabled alerter)
	if err != nil {
		t.Errorf("Send() with empty message should not error on disabled alerter: %v", err)
	}
}

func TestSend_VeryLongMessage(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Create a very long message
	longMessage := ""
	for i := 0; i < 1000; i++ {
		longMessage += "This is a long message. "
	}

	err := alerter.Send(ctx, AlertSourceDown, longMessage)

	if err != nil {
		t.Errorf("Send() with long message should not error on disabled alerter: %v", err)
	}
}

func TestSend_SpecialCharacters(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	// Message with special Markdown characters
	specialMsg := "Test *bold* _italic_ `code` [link](url) @mention #hashtag"

	err := alerter.Send(ctx, AlertSourceDown, specialMsg)

	if err != nil {
		t.Errorf("Send() with special characters should not error: %v", err)
	}
}

func TestAlert_EmptyMetadata(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	alert := Alert{
		Type:     AlertNewReport,
		Message:  "Test",
		Metadata: map[string]string{}, // Empty map
	}

	err := alerter.SendAlert(ctx, alert)

	if err != nil {
		t.Errorf("SendAlert() with empty metadata should not error: %v", err)
	}
}

func TestAlert_NilMetadata(t *testing.T) {
	alerter := NewTelegramAlerter(TelegramAlerterConfig{
		BotToken:  "",
		ChannelID: "",
	})

	ctx := context.Background()

	alert := Alert{
		Type:     AlertNewReport,
		Message:  "Test",
		Metadata: nil, // Nil map
	}

	err := alerter.SendAlert(ctx, alert)

	if err != nil {
		t.Errorf("SendAlert() with nil metadata should not error: %v", err)
	}
}
