package storage

import (
	"database/sql/driver"
	"encoding/json"
	"time"
)

// User represents a Telegram user
type User struct {
	TelegramID        int64      `json:"telegram_id"`
	Username          string     `json:"username"`
	SubscriptionType  string     `json:"subscription_type"` // "free", "monthly", "yearly"
	SubscriptionUntil *time.Time `json:"subscription_until"`
	CreatedAt         time.Time  `json:"created_at"`
	// Admin management fields
	IsBlocked     bool       `json:"is_blocked"`
	BlockType     string     `json:"block_type,omitempty"` // "full", "soft"
	BlockedReason string     `json:"blocked_reason,omitempty"`
	BlockedAt     *time.Time `json:"blocked_at,omitempty"`
	// Notification preferences
	NotificationSettings *NotificationSettings `json:"notification_settings,omitempty"`
	// Trial tracking
	TrialUsedAt *time.Time `json:"trial_used_at,omitempty"` // When user activated 7-day trial
}

// NotificationSettings stores user notification preferences for Telegram alerts
type NotificationSettings struct {
	Enabled    bool            `json:"enabled"`
	Events     map[string]bool `json:"events"`      // event_type -> enabled
	TagFilter  *string         `json:"tag_filter"`  // nil = all tags
	QuietHours *QuietHours     `json:"quiet_hours"` // nil = no quiet hours
}

// QuietHours defines time range when notifications are muted
type QuietHours struct {
	From int `json:"from"` // 0-23 hour
	To   int `json:"to"`   // 0-23 hour
}

// DefaultNotificationSettings returns default notification settings
func DefaultNotificationSettings() *NotificationSettings {
	return &NotificationSettings{
		Enabled: true,
		Events: map[string]bool{
			"spike":       true,
			"milestone":   true,
			"security":    true,
			"expiring":    true,
			"first_click": false,
			"geo_new":     false,
			"ref_new":     false,
		},
		TagFilter:  nil,
		QuietHours: nil,
	}
}

// Scan implements sql.Scanner interface for NotificationSettings
func (n *NotificationSettings) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, n)
}

// Value implements driver.Valuer interface for NotificationSettings
func (n NotificationSettings) Value() (driver.Value, error) {
	return json.Marshal(n)
}

// Link represents a shortened URL
type Link struct {
	ID              string           `json:"id"`
	ShortCode       string           `json:"short_code"`
	LongURL         string           `json:"long_url"`
	UserID          int64            `json:"user_id"`
	SmartLinkConfig *SmartLinkConfig `json:"smart_link_config"`
	CreatedAt       time.Time        `json:"created_at"`
	// Admin management fields
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	IsBlocked     bool       `json:"is_blocked"`
	BlockedReason string     `json:"blocked_reason,omitempty"`
	BlockedAt     *time.Time `json:"blocked_at,omitempty"`
	// Abuse protection fields (from 005_abuse_protection.sql)
	State            string  `json:"state"`             // active, quarantined, blocked, expired, deleted
	RiskScore        int     `json:"risk_score"`        // 0-100
	RiskFactors      []byte  `json:"risk_factors"`      // JSONB
	QuarantineReason string  `json:"quarantine_reason"`
	// Soft delete fields (from 007_soft_delete.sql)
	IsDeleted bool       `json:"is_deleted"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// SmartLinkConfig holds platform-specific and geo-targeted URLs
type SmartLinkConfig struct {
	IOSUrl     string            `json:"ios_url,omitempty"`
	AndroidUrl string            `json:"android_url,omitempty"`
	DefaultUrl string            `json:"default_url"`
	GeoTargets map[string]string `json:"geo_targets,omitempty"` // ISO country code -> URL (e.g., "RU" -> "https://...")
}

// Scan implements sql.Scanner interface for SmartLinkConfig
func (s *SmartLinkConfig) Scan(value interface{}) error {
	if value == nil {
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, s)
}

// Value implements driver.Valuer interface for SmartLinkConfig
func (s SmartLinkConfig) Value() (driver.Value, error) {
	return json.Marshal(s)
}

// Click represents aggregated click statistics
type Click struct {
	ID       int64     `json:"id"`
	LinkID   string    `json:"link_id"`
	Date     time.Time `json:"date"`
	Count    int       `json:"count"`
	Country  string    `json:"country"`
	Platform string    `json:"platform"`
}

// Payment represents a payment record
type Payment struct {
	ID                string    `json:"id"`
	UserID            int64     `json:"user_id"`
	Amount            int       `json:"amount"`
	Currency          string    `json:"currency"`
	Status            string    `json:"status"` // "pending", "completed", "failed"
	Provider          string    `json:"provider"`
	ProviderPaymentID string    `json:"provider_payment_id"` // Telegram charge_id for refunds
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// LinkStats holds statistics for a link
type LinkStats struct {
	ShortCode    string         `json:"short_code"`
	LongURL      string         `json:"long_url"`
	TotalClicks  int            `json:"total_clicks"`
	CreatedAt    time.Time      `json:"created_at"`
	ClicksByDate []ClickByDate  `json:"clicks_by_date"`
	ClicksByPlatform []ClickByPlatform `json:"clicks_by_platform"`
}

// ClickByDate holds click count for a specific date
type ClickByDate struct {
	Date  time.Time `json:"date"`
	Count int       `json:"count"`
}

// ClickByPlatform holds click count for a platform
type ClickByPlatform struct {
	Platform string `json:"platform"`
	Count    int    `json:"count"`
}

// UserStats holds user's total statistics
type UserStats struct {
	TotalLinks  int `json:"total_links"`
	TotalClicks int `json:"total_clicks"`
}

// IsSubscribed checks if user has active subscription
func (u *User) IsSubscribed() bool {
	if u.SubscriptionUntil == nil {
		return false
	}
	return u.SubscriptionUntil.After(time.Now())
}

// IsFreeUser checks if user is on free tier
func (u *User) IsFreeUser() bool {
	return u.SubscriptionType == "free" || !u.IsSubscribed()
}

// IsExpired checks if link has expired (for free user links)
func (l *Link) IsExpired() bool {
	if l.ExpiresAt == nil {
		return false
	}
	return l.ExpiresAt.Before(time.Now())
}

// TimeUntilExpiry returns duration until link expires (negative if expired)
func (l *Link) TimeUntilExpiry() time.Duration {
	if l.ExpiresAt == nil {
		return 0
	}
	return time.Until(*l.ExpiresAt)
}

// IsBlockedOrExpired checks if link cannot be used
func (l *Link) IsBlockedOrExpired() bool {
	return l.IsBlocked || l.IsExpired()
}

// ExpiryStatus returns status string for admin display
func (l *Link) ExpiryStatus() string {
	// Check state field first (from abuse protection)
	if l.State == "quarantined" {
		return "quarantined"
	}
	if l.State == "blocked" || l.IsBlocked {
		return "blocked"
	}
	if l.State == "expired" {
		return "expired"
	}
	if l.State == "deleted" {
		return "deleted"
	}
	// Fall back to expiration-based logic
	if l.ExpiresAt == nil {
		return "active"
	}
	remaining := l.TimeUntilExpiry()
	if remaining < 0 {
		return "expired"
	}
	if remaining < 6*time.Hour {
		return "expiring_soon"
	}
	return "active"
}

// ========================================
// Event models for AAA WebApp
// ========================================

// EventType constants
const (
	// Link lifecycle
	EventTypeCreated   = "created"   // link created
	EventTypeUpdated   = "updated"   // link updated
	EventTypeDeleted   = "deleted"   // soft-delete
	EventTypeRestored  = "restored"  // restore from soft-delete
	EventTypeExpired   = "expired"   // TTL expired
	EventTypeExpiring  = "expiring"  // link expires in 24h

	// Traffic & Analytics
	EventTypeFirstClick = "first_click" // first click on link
	EventTypeMilestone  = "milestone"   // 10/50/100/500/1k clicks
	EventTypeSpike      = "spike"       // +300% clicks/hour
	EventTypeGeoNew     = "geo_new"     // click from new country
	EventTypeRefNew     = "ref_new"     // traffic from new source
	EventTypeSmartLink  = "smartlink"   // geo-rule triggered

	// Security
	EventTypeSecurity   = "security"   // blocklist / quarantine
	EventTypeUnblocked  = "unblocked"  // link unblocked after appeal
	EventTypeBotTraffic = "bot"        // bot traffic detected
	EventTypeSuspicious = "suspicious" // suspicious activity (same IP flood)

	// Account
	EventTypeLimitWarn = "limit_warn" // 80% of link limit used
)

// EventSeverity constants
const (
	EventSeverityInfo     = 1 // info (blue)
	EventSeverityWarning  = 2 // warn (yellow)
	EventSeverityCritical = 3 // critical (red)
)

// UserEvent represents an event in user's activity feed
type UserEvent struct {
	ID        int64                  `json:"id"`
	UserID    int64                  `json:"user_id"`
	LinkID    *string                `json:"link_id,omitempty"`
	EventType string                 `json:"event_type"`
	Severity  int                    `json:"severity"` // 1=info, 2=warn, 3=critical
	Title     string                 `json:"title"`
	Data      map[string]interface{} `json:"data,omitempty"`
	DedupeKey *string                `json:"-"` // not exposed to API
	CreatedAt time.Time              `json:"created_at"`
	ShortCode string                 `json:"short_code,omitempty"` // derived from link_id
	IsRead    bool                   `json:"is_read"`              // computed from last_events_read_at
}

// ========================================
// Tag models for AAA WebApp
// ========================================

// LinkTag represents a tag assigned to a link
type LinkTag struct {
	LinkID    string    `json:"link_id"`
	Tag       string    `json:"tag"`
	CreatedAt time.Time `json:"created_at"`
}

// UserTag represents a tag in user's palette
type UserTag struct {
	UserID    int64     `json:"user_id"`
	Tag       string    `json:"tag"`
	Color     string    `json:"color"`
	CreatedAt time.Time `json:"created_at"`
}

// TagCount represents a tag with its usage count
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// ========================================
// UTM Campaign Analytics Models
// ========================================

// UTMParams holds UTM tracking parameters from redirect request
type UTMParams struct {
	Source   string `json:"utm_source"`
	Medium   string `json:"utm_medium"`
	Campaign string `json:"utm_campaign"`
	Content  string `json:"utm_content"`
	Term     string `json:"utm_term"`
}

// IsEmpty returns true if no UTM params are set
func (u *UTMParams) IsEmpty() bool {
	return u.Source == "" && u.Medium == "" && u.Campaign == "" && u.Content == "" && u.Term == ""
}

// CampaignClick represents aggregated campaign click data
type CampaignClick struct {
	ID          int64     `json:"id"`
	LinkID      string    `json:"link_id"`
	Date        time.Time `json:"date"`
	UTMSource   string    `json:"utm_source"`
	UTMMedium   string    `json:"utm_medium"`
	UTMCampaign string    `json:"utm_campaign"`
	UTMContent  string    `json:"utm_content"`
	UTMTerm     string    `json:"utm_term"`
	Count       int       `json:"count"`
}

// CampaignStats holds campaign statistics for a link
type CampaignStats struct {
	TotalClicks int                 `json:"total_clicks"`
	ByCampaign  []CampaignBreakdown `json:"by_campaign"`
	BySource    []CampaignBreakdown `json:"by_source"`
	ByMedium    []CampaignBreakdown `json:"by_medium"`
}

// CampaignBreakdown represents aggregated count by dimension
type CampaignBreakdown struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// UserCampaignOverview holds user-level campaign statistics
type UserCampaignOverview struct {
	TotalClicks  int                 `json:"total_clicks"`
	TopCampaigns []CampaignBreakdown `json:"top_campaigns"`
	TopSources   []CampaignBreakdown `json:"top_sources"`
	TopMediums   []CampaignBreakdown `json:"top_mediums"`
}

// UTMTemplate represents a user's UTM template for quick URL generation
type UTMTemplate struct {
	ID          string    `json:"id"`
	UserID      int64     `json:"user_id"`
	Name        string    `json:"name"`
	UTMSource   string    `json:"utm_source"`
	UTMMedium   string    `json:"utm_medium"`
	UTMCampaign string    `json:"utm_campaign"`
	UTMContent  string    `json:"utm_content"`
	UTMTerm     string    `json:"utm_term"`
	IsSystem    bool      `json:"is_system"`
	CreatedAt   time.Time `json:"created_at"`
}
