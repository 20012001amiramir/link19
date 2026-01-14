package analytics

import (
	"time"

	"github.com/posthog/posthog-go"
)

// Tracker handles PostHog event tracking
type Tracker struct {
	client      posthog.Client
	enabled     bool
	environment string
}

// NewTracker creates a new PostHog tracker
func NewTracker(apiKey, environment string) (*Tracker, error) {
	if apiKey == "" {
		// Return disabled tracker if no API key
		return &Tracker{enabled: false}, nil
	}

	client, err := posthog.NewWithConfig(apiKey, posthog.Config{
		Endpoint:  "https://eu.i.posthog.com", // EU hosting for GDPR
		BatchSize: 1,                          // Send immediately
		Interval:  1 * time.Second,
	})
	if err != nil {
		return nil, err
	}

	return &Tracker{
		client:      client,
		enabled:     true,
		environment: environment,
	}, nil
}

// Close flushes and closes the PostHog client
func (t *Tracker) Close() error {
	if !t.enabled {
		return nil
	}
	return t.client.Close()
}

// TrackRedirectClick tracks a click on a short link
func (t *Tracker) TrackRedirectClick(props RedirectClickProps) {
	if !t.enabled {
		return
	}

	distinctID := props.VisitorID
	if props.UserID != "" {
		distinctID = props.UserID
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: distinctID,
		Event:      "redirect_click",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("destination_domain", props.DestinationDomain).
			Set("destination_url", props.DestinationURL).
			Set("geo_country", props.Country).
			Set("geo_city", props.City).
			Set("device_type", props.DeviceType).
			Set("os", props.OS).
			Set("browser", props.Browser).
			Set("referrer", props.Referrer).
			Set("referrer_domain", props.ReferrerDomain).
			Set("is_unique", props.IsUnique).
			Set("is_bot", props.IsBot).
			Set("click_quality_score", props.QualityScore).
			Set("redirect_latency_ms", props.LatencyMS).
			Set("source", "redirect").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// TrackBotStarted tracks when a user starts the Telegram bot
func (t *Tracker) TrackBotStarted(props BotStartedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.TelegramID,
		Event:      "tg_bot_started",
		Properties: posthog.NewProperties().
			Set("start_param", props.StartParam).
			Set("is_first", props.IsFirst).
			Set("referrer_type", props.ReferrerType).
			Set("source", "tg_bot").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})

	// Set user properties
	t.client.Enqueue(posthog.Identify{
		DistinctId: props.TelegramID,
		Properties: posthog.NewProperties().
			Set("telegram_id", props.TelegramID).
			Set("first_seen", time.Now().Format(time.RFC3339)),
	})
}

// TrackBotRestarted tracks when an existing user restarts the bot
func (t *Tracker) TrackBotRestarted(props BotRestartedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.TelegramID,
		Event:      "tg_bot_restarted",
		Properties: posthog.NewProperties().
			Set("start_param", props.StartParam).
			Set("days_since_last", props.DaysSinceLast).
			Set("source", "tg_bot").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// TrackLinkCreated tracks when a user creates a short link
func (t *Tracker) TrackLinkCreated(props LinkCreatedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.TelegramID,
		Event:      "tg_link_created",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("destination_domain", props.DestinationDomain).
			Set("destination_url", props.DestinationURL).
			Set("created_method", props.CreatedMethod).
			Set("is_first_link", props.IsFirstLink).
			Set("links_total", props.LinksTotal).
			Set("subscription_plan", props.SubscriptionPlan).
			Set("has_custom_alias", props.HasCustomAlias).
			Set("source", "tg_bot").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})

	// Update user properties
	t.client.Enqueue(posthog.Identify{
		DistinctId: props.TelegramID,
		Properties: posthog.NewProperties().
			Set("links_created_count", props.LinksTotal).
			Set("subscription_plan", props.SubscriptionPlan).
			Set("last_link_created", time.Now().Format(time.RFC3339)),
	})
}

// TrackLinkDeleted tracks when a user deletes a link
func (t *Tracker) TrackLinkDeleted(props LinkDeletedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.TelegramID,
		Event:      "tg_link_deleted",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("total_clicks", props.TotalClicks).
			Set("link_age_days", props.LinkAgeDays).
			Set("source", "tg_bot").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// TrackStatsViewed tracks when a user views link statistics
func (t *Tracker) TrackStatsViewed(props StatsViewedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.TelegramID,
		Event:      "tg_stats_viewed",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("clicks_shown", props.ClicksShown).
			Set("source", "tg_bot").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// TrackInterstitialShown tracks when interstitial page is shown
func (t *Tracker) TrackInterstitialShown(props InterstitialProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.VisitorID,
		Event:      "redirect_interstitial_shown",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("delay_seconds", props.DelaySeconds).
			Set("source", "redirect").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// TrackWebLinkCreated tracks when a link is created from the web
func (t *Tracker) TrackWebLinkCreated(props WebLinkCreatedProps) {
	if !t.enabled {
		return
	}

	t.client.Enqueue(posthog.Capture{
		DistinctId: props.AnonID,
		Event:      "web_link_created",
		Properties: posthog.NewProperties().
			Set("short_code", props.ShortCode).
			Set("destination_domain", props.DestinationDomain).
			Set("source", "web").
			Set("environment", t.environment),
		Timestamp: time.Now(),
	})
}

// IdentityMerge merges anonymous web user with Telegram user
func (t *Tracker) IdentityMerge(anonID, telegramID string) {
	if !t.enabled || anonID == "" || telegramID == "" {
		return
	}

	t.client.Enqueue(posthog.Alias{
		DistinctId: telegramID,
		Alias:      anonID,
	})
}

// RedirectClickProps contains properties for redirect click event
type RedirectClickProps struct {
	VisitorID         string
	UserID            string
	ShortCode         string
	DestinationDomain string
	DestinationURL    string
	Country           string
	City              string
	DeviceType        string
	OS                string
	Browser           string
	Referrer          string
	ReferrerDomain    string
	IsUnique          bool
	IsBot             bool
	QualityScore      int
	LatencyMS         int64
}

// BotStartedProps contains properties for bot started event
type BotStartedProps struct {
	TelegramID   string
	StartParam   string
	IsFirst      bool
	ReferrerType string
}

// BotRestartedProps contains properties for bot restarted event
type BotRestartedProps struct {
	TelegramID    string
	StartParam    string
	DaysSinceLast int
}

// LinkCreatedProps contains properties for link created event
type LinkCreatedProps struct {
	TelegramID        string
	ShortCode         string
	DestinationDomain string
	DestinationURL    string
	CreatedMethod     string // "bot_command", "bot_message", "web", "api"
	IsFirstLink       bool
	LinksTotal        int
	SubscriptionPlan  string
	HasCustomAlias    bool
}

// LinkDeletedProps contains properties for link deleted event
type LinkDeletedProps struct {
	TelegramID  string
	ShortCode   string
	TotalClicks int
	LinkAgeDays int
}

// StatsViewedProps contains properties for stats viewed event
type StatsViewedProps struct {
	TelegramID  string
	ShortCode   string
	ClicksShown int
}

// InterstitialProps contains properties for interstitial events
type InterstitialProps struct {
	VisitorID    string
	ShortCode    string
	DelaySeconds int
}

// WebLinkCreatedProps contains properties for web link creation
type WebLinkCreatedProps struct {
	AnonID            string
	ShortCode         string
	DestinationDomain string
}
