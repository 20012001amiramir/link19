package redirect

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"redirectpro/internal/notifications"
	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// Analytics handles click tracking
type Analytics struct {
	postgres *storage.PostgresDB
	redis    *storage.RedisClient
	logger   *logger.Logger
	notifier *notifications.Service
}

// SetNotificationService sets the notification service for sending Telegram notifications
func (a *Analytics) SetNotificationService(svc *notifications.Service) {
	a.notifier = svc
}

// NewAnalytics creates a new analytics tracker
func NewAnalytics(postgres *storage.PostgresDB, redis *storage.RedisClient) *Analytics {
	return &Analytics{
		postgres: postgres,
		redis:    redis,
		logger:   logger.New("analytics"),
	}
}

// TrackClick tracks a click on a short link
func (a *Analytics) TrackClick(shortCode string, r *http.Request) {
	ctx := context.Background()
	clientIP := a.getClientIP(r)
	userAgent := r.UserAgent()

	// Get link from database early (need for events)
	link, err := a.postgres.GetLink(shortCode)
	if err != nil || link == nil {
		a.logger.Error("Failed to get link for analytics: %v", err)
		return
	}

	// ALWAYS increment raw clicks counter (total clicks without deduplication)
	rawClicksKey := fmt.Sprintf("clicks_raw:%s", shortCode)
	a.redis.GetClient().Incr(ctx, rawClicksKey)

	// Track hourly clicks for anomaly detection
	now := time.Now()
	hourlyKey := fmt.Sprintf("clicks_hourly:%s:%s", shortCode, now.Format("2006010215"))
	a.redis.GetClient().Incr(ctx, hourlyKey)
	a.redis.GetClient().Expire(ctx, hourlyKey, 48*time.Hour) // Keep 48h for historical comparison

	// Extract analytics data early (needed for events)
	platform := a.detectPlatform(userAgent)
	country := a.detectCountry(r)
	referrer := a.extractReferrerDomain(r)

	// Check for bot traffic
	if a.isBot(userAgent) {
		a.createBotEvent(link, userAgent)
		// Still track raw clicks but don't count as unique
		return
	}

	// Check for anomaly (spike detection) and create event if detected
	a.checkForAnomaly(ctx, shortCode, hourlyKey, link)

	// Click fraud protection: Check if this IP already clicked this link recently
	dedupeKey := fmt.Sprintf("click_dedupe:%s:%s", shortCode, clientIP)
	exists, err := a.redis.GetClient().Exists(ctx, dedupeKey).Result()
	if err == nil && exists > 0 {
		// IP already clicked this link in the last 24 hours - skip unique tracking
		a.logger.Debug("Duplicate click detected from IP %s for link %s", clientIP, shortCode)
		return
	}

	// Mark this IP as having clicked this link (24h TTL)
	_ = a.redis.GetClient().Set(ctx, dedupeKey, "1", 24*time.Hour).Err()

	// Get previous click count for first_click and milestone detection
	prevClicks, _ := a.redis.GetClickCount(shortCode)

	// Increment Redis counter for unique clicks (real-time stats)
	if err := a.redis.IncrementClickCounter(shortCode); err != nil {
		a.logger.Error("Failed to increment click counter: %v", err)
	}

	// Check for first click event
	if prevClicks == 0 {
		a.createFirstClickEvent(link)
	}

	// Check for milestone events (10, 50, 100, 500, 1000)
	newClicks := int(prevClicks) + 1
	a.checkMilestone(link, newClicks)

	// Check for new country event
	a.checkNewCountry(link, country)

	// Check for new referrer event
	a.checkNewReferrer(link, referrer)

	// Store in PostgreSQL (aggregated)
	date := now.Truncate(24 * time.Hour)
	if err := a.postgres.IncrementClickWithReferrer(link.ID, country, platform, referrer, date); err != nil {
		a.logger.Error("Failed to store click analytics: %v", err)
	}

	// Track UTM campaign parameters if present
	utmParams := a.extractUTMParams(r)
	if !utmParams.IsEmpty() {
		if err := a.postgres.IncrementCampaignClick(link.ID, date, utmParams); err != nil {
			a.logger.Error("Failed to store campaign click: %v", err)
		}
	}
}

// extractUTMParams extracts UTM tracking parameters from request URL
func (a *Analytics) extractUTMParams(r *http.Request) *storage.UTMParams {
	query := r.URL.Query()

	params := &storage.UTMParams{
		Source:   truncateString(strings.TrimSpace(query.Get("utm_source")), 100),
		Medium:   truncateString(strings.TrimSpace(query.Get("utm_medium")), 100),
		Campaign: truncateString(strings.TrimSpace(query.Get("utm_campaign")), 100),
		Content:  truncateString(strings.TrimSpace(query.Get("utm_content")), 100),
		Term:     truncateString(strings.TrimSpace(query.Get("utm_term")), 100),
	}

	return params
}

// truncateString truncates string to max length
func truncateString(s string, maxLen int) string {
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

// checkForAnomaly checks if there's a traffic spike
func (a *Analytics) checkForAnomaly(ctx context.Context, shortCode, currentHourlyKey string, link *storage.Link) {
	// Get current hour clicks
	currentClicks, err := a.redis.GetClient().Get(ctx, currentHourlyKey).Int64()
	if err != nil || currentClicks < 10 {
		return // Not enough data or error
	}

	// Get average from previous hours (simple moving average from last 24 hours)
	avgKey := fmt.Sprintf("clicks_avg:%s", shortCode)
	avgClicks, err := a.redis.GetClient().Get(ctx, avgKey).Int64()
	if err != nil {
		// First time - set initial average
		a.redis.GetClient().Set(ctx, avgKey, currentClicks, 7*24*time.Hour)
		return
	}

	// Update moving average (exponential moving average with alpha=0.1)
	newAvg := int64(float64(avgClicks)*0.9 + float64(currentClicks)*0.1)
	a.redis.GetClient().Set(ctx, avgKey, newAvg, 7*24*time.Hour)

	// Check for spike (10x average = anomaly)
	if avgClicks > 0 && currentClicks > avgClicks*10 {
		// Mark anomaly detected
		anomalyKey := fmt.Sprintf("anomaly:%s", shortCode)
		exists, _ := a.redis.GetClient().Exists(ctx, anomalyKey).Result()
		if exists == 0 {
			// First detection - set flag with 1 hour TTL (don't spam alerts)
			a.redis.GetClient().Set(ctx, anomalyKey, currentClicks, time.Hour)
			spikeFactor := currentClicks / avgClicks
			a.logger.Warn("ANOMALY DETECTED for link %s: %d clicks (avg: %d) - spike %dx", shortCode, currentClicks, avgClicks, spikeFactor)

			// Create spike event
			severity := storage.EventSeverityWarning
			if spikeFactor >= 20 {
				severity = storage.EventSeverityCritical
			}
			dedupeKey := fmt.Sprintf("spike:%s:%s", shortCode, time.Now().Format("2006010215"))
			title := fmt.Sprintf("Всплеск трафика: %dx (+%d кликов/час)", spikeFactor, currentClicks)
			data := map[string]interface{}{
				"current":      currentClicks,
				"average":      avgClicks,
				"spike_factor": spikeFactor,
			}
			err := a.postgres.CreateEvent(
				link.UserID,
				&link.ID,
				storage.EventTypeSpike,
				severity,
				title,
				data,
				&dedupeKey,
			)
			// Send Telegram notification
			if err == nil && a.notifier != nil {
				event := &storage.UserEvent{
					UserID:    link.UserID,
					EventType: storage.EventTypeSpike,
					Title:     title,
					Severity:  severity,
					Data:      map[string]interface{}{"multiplier": spikeFactor},
				}
				_ = a.notifier.NotifyEvent(event, link)
			}
		}
	}
}

// isBot checks if user agent is a bot
func (a *Analytics) isBot(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	botKeywords := []string{
		"bot", "crawler", "spider", "scraper",
		"googlebot", "bingbot", "slurp", "duckduckbot",
		"baiduspider", "yandexbot", "facebookexternalhit",
		"twitterbot", "linkedinbot", "whatsapp", "telegrambot",
		"applebot", "semrushbot", "ahrefsbot", "mj12bot",
	}
	for _, keyword := range botKeywords {
		if strings.Contains(ua, keyword) {
			return true
		}
	}
	return false
}

// createBotEvent creates bot traffic detected event
func (a *Analytics) createBotEvent(link *storage.Link, userAgent string) {
	// Only create one bot event per link per hour
	dedupeKey := fmt.Sprintf("bot:%s:%s", link.ShortCode, time.Now().Format("2006010215"))
	_ = a.postgres.CreateEvent(
		link.UserID,
		&link.ID,
		storage.EventTypeBotTraffic,
		storage.EventSeverityInfo,
		"Обнаружен бот-трафик",
		map[string]interface{}{
			"user_agent": userAgent,
		},
		&dedupeKey,
	)
}

// createFirstClickEvent creates first click event and sends notification
func (a *Analytics) createFirstClickEvent(link *storage.Link) {
	dedupeKey := fmt.Sprintf("first_click:%s", link.ShortCode)
	err := a.postgres.CreateEvent(
		link.UserID,
		&link.ID,
		storage.EventTypeFirstClick,
		storage.EventSeverityInfo,
		fmt.Sprintf("Первый клик по ссылке %s", link.ShortCode),
		nil,
		&dedupeKey,
	)
	// Send Telegram notification if notifier is configured
	if err == nil && a.notifier != nil {
		event := &storage.UserEvent{
			UserID:    link.UserID,
			EventType: storage.EventTypeFirstClick,
			Title:     fmt.Sprintf("Первый клик по ссылке %s", link.ShortCode),
			Severity:  storage.EventSeverityInfo,
		}
		_ = a.notifier.NotifyEvent(event, link)
	}
}

// checkMilestone checks and creates milestone events (10, 50, 100, 500, 1000)
func (a *Analytics) checkMilestone(link *storage.Link, clicks int) {
	milestones := []int{10, 50, 100, 500, 1000, 5000, 10000}
	for _, milestone := range milestones {
		if clicks == milestone {
			dedupeKey := fmt.Sprintf("milestone:%s:%d", link.ShortCode, milestone)
			title := fmt.Sprintf("Достижение: %d кликов!", milestone)
			data := map[string]interface{}{"milestone": milestone}
			err := a.postgres.CreateEvent(
				link.UserID,
				&link.ID,
				storage.EventTypeMilestone,
				storage.EventSeverityInfo,
				title,
				data,
				&dedupeKey,
			)
			// Send Telegram notification
			if err == nil && a.notifier != nil {
				event := &storage.UserEvent{
					UserID:    link.UserID,
					EventType: storage.EventTypeMilestone,
					Title:     title,
					Severity:  storage.EventSeverityInfo,
					Data:      map[string]interface{}{"clicks": milestone},
				}
				_ = a.notifier.NotifyEvent(event, link)
			}
			break
		}
	}
}

// checkNewCountry checks if this is a click from a new country
func (a *Analytics) checkNewCountry(link *storage.Link, country string) {
	if country == "" || country == "Unknown" {
		return
	}

	// Check if we've seen this country before for this link
	seenKey := fmt.Sprintf("seen_country:%s:%s", link.ShortCode, country)
	ctx := context.Background()
	exists, _ := a.redis.GetClient().Exists(ctx, seenKey).Result()
	if exists > 0 {
		return // Already seen this country
	}

	// Mark country as seen (permanent, no TTL)
	a.redis.GetClient().Set(ctx, seenKey, "1", 0)

	// Create event
	countryName := a.getCountryName(country)
	dedupeKey := fmt.Sprintf("geo_new:%s:%s", link.ShortCode, country)
	title := fmt.Sprintf("Новая страна: %s", countryName)
	data := map[string]interface{}{
		"country_code": country,
		"country_name": countryName,
	}
	err := a.postgres.CreateEvent(
		link.UserID,
		&link.ID,
		storage.EventTypeGeoNew,
		storage.EventSeverityInfo,
		title,
		data,
		&dedupeKey,
	)
	// Send Telegram notification
	if err == nil && a.notifier != nil {
		event := &storage.UserEvent{
			UserID:    link.UserID,
			EventType: storage.EventTypeGeoNew,
			Title:     title,
			Severity:  storage.EventSeverityInfo,
			Data:      map[string]interface{}{"country": countryName},
		}
		_ = a.notifier.NotifyEvent(event, link)
	}
}

// checkNewReferrer checks if this is traffic from a new source
func (a *Analytics) checkNewReferrer(link *storage.Link, referrer string) {
	if referrer == "" || referrer == "direct" || referrer == "unknown" {
		return
	}

	// Check if we've seen this referrer before for this link
	seenKey := fmt.Sprintf("seen_ref:%s:%s", link.ShortCode, referrer)
	ctx := context.Background()
	exists, _ := a.redis.GetClient().Exists(ctx, seenKey).Result()
	if exists > 0 {
		return // Already seen this referrer
	}

	// Mark referrer as seen (permanent, no TTL)
	a.redis.GetClient().Set(ctx, seenKey, "1", 0)

	// Create event
	dedupeKey := fmt.Sprintf("ref_new:%s:%s", link.ShortCode, referrer)
	title := fmt.Sprintf("Новый источник: %s", referrer)
	data := map[string]interface{}{"referrer": referrer}
	err := a.postgres.CreateEvent(
		link.UserID,
		&link.ID,
		storage.EventTypeRefNew,
		storage.EventSeverityInfo,
		title,
		data,
		&dedupeKey,
	)
	// Send Telegram notification
	if err == nil && a.notifier != nil {
		event := &storage.UserEvent{
			UserID:    link.UserID,
			EventType: storage.EventTypeRefNew,
			Title:     title,
			Severity:  storage.EventSeverityInfo,
			Data:      data,
		}
		_ = a.notifier.NotifyEvent(event, link)
	}
}

// getCountryName returns human-readable country name
func (a *Analytics) getCountryName(code string) string {
	countries := map[string]string{
		"RU": "Россия", "US": "США", "GB": "Великобритания",
		"DE": "Германия", "FR": "Франция", "IT": "Италия",
		"ES": "Испания", "UA": "Украина", "BY": "Беларусь",
		"KZ": "Казахстан", "PL": "Польша", "NL": "Нидерланды",
		"TR": "Турция", "CN": "Китай", "JP": "Япония",
		"KR": "Южная Корея", "IN": "Индия", "BR": "Бразилия",
		"CA": "Канада", "AU": "Австралия", "IL": "Израиль",
		"AE": "ОАЭ", "TH": "Таиланд", "VN": "Вьетнам",
		"ID": "Индонезия", "MY": "Малайзия", "SG": "Сингапур",
	}
	if name, ok := countries[code]; ok {
		return name
	}
	return code
}

// extractReferrerDomain extracts domain from Referer header
func (a *Analytics) extractReferrerDomain(r *http.Request) string {
	referer := r.Header.Get("Referer")
	if referer == "" {
		return "direct"
	}

	parsed, err := url.Parse(referer)
	if err != nil {
		return "unknown"
	}

	host := strings.ToLower(parsed.Host)

	// Normalize common referrers
	switch {
	case strings.Contains(host, "t.me") || strings.Contains(host, "telegram"):
		return "telegram"
	case strings.Contains(host, "instagram"):
		return "instagram"
	case strings.Contains(host, "facebook") || strings.Contains(host, "fb."):
		return "facebook"
	case strings.Contains(host, "twitter") || strings.Contains(host, "x.com"):
		return "twitter"
	case strings.Contains(host, "vk.com") || strings.Contains(host, "vkontakte"):
		return "vk"
	case strings.Contains(host, "youtube"):
		return "youtube"
	case strings.Contains(host, "tiktok"):
		return "tiktok"
	case strings.Contains(host, "google"):
		return "google"
	case strings.Contains(host, "yandex"):
		return "yandex"
	default:
		return host
	}
}

// detectPlatform detects platform from User-Agent
func (a *Analytics) detectPlatform(userAgent string) string {
	ua := strings.ToLower(userAgent)

	// Mobile platforms
	if strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad") {
		return "iOS"
	}
	if strings.Contains(ua, "android") {
		return "Android"
	}
	if strings.Contains(ua, "windows phone") {
		return "Windows Phone"
	}

	// Desktop platforms
	if strings.Contains(ua, "windows") {
		return "Windows"
	}
	if strings.Contains(ua, "macintosh") || strings.Contains(ua, "mac os") {
		return "macOS"
	}
	if strings.Contains(ua, "linux") {
		return "Linux"
	}

	// Bots
	if strings.Contains(ua, "bot") || strings.Contains(ua, "crawler") || strings.Contains(ua, "spider") {
		return "Bot"
	}

	return "Unknown"
}

// detectCountry detects country from IP (placeholder for MVP)
func (a *Analytics) detectCountry(r *http.Request) string {
	// MVP: Return "Unknown"
	// In production, use GeoIP database or API:
	// - MaxMind GeoLite2 (free)
	// - ip-api.com (free tier)
	// - CloudFlare headers (CF-IPCountry)

	// Check CloudFlare header if behind CF
	if country := r.Header.Get("CF-IPCountry"); country != "" {
		return country
	}

	return "Unknown"
}

// getClientIP extracts real client IP from request (private method for click tracking)
func (a *Analytics) getClientIP(r *http.Request) string {
	// Priority 1: Check CF-Connecting-IP header (Cloudflare)
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}

	// Priority 2: Check X-Real-IP header (nginx)
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}

	// Priority 3: Check X-Forwarded-For header
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ips := strings.Split(xff, ",")
		return strings.TrimSpace(ips[0])
	}

	// Fallback to RemoteAddr
	ip := r.RemoteAddr
	if colon := strings.LastIndex(ip, ":"); colon != -1 {
		ip = ip[:colon]
	}
	return ip
}

// GetRealIP extracts real IP from request (public method for backward compatibility)
func (a *Analytics) GetRealIP(r *http.Request) string {
	return a.getClientIP(r)
}
