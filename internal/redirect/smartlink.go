package redirect

import (
	"strings"

	"redirectpro/internal/storage"
)

// SmartLink handles platform-specific redirects
type SmartLink struct{}

// NewSmartLink creates a new smart link handler
func NewSmartLink() *SmartLink {
	return &SmartLink{}
}

// ResolveURL determines target URL based on country (geo) and user agent (platform)
// Priority: Geo > Platform > Default
func (s *SmartLink) ResolveURL(userAgent string, country string, config *storage.SmartLinkConfig) string {
	if config == nil {
		return ""
	}

	// 1. Check geo-targeting first (highest priority)
	if config.GeoTargets != nil && country != "" && country != "Unknown" {
		if geoURL, ok := config.GeoTargets[strings.ToUpper(country)]; ok && geoURL != "" {
			return geoURL
		}
	}

	// 2. Check platform-specific URLs
	ua := strings.ToLower(userAgent)

	// iOS devices
	if strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad") {
		if config.IOSUrl != "" {
			return config.IOSUrl
		}
	}

	// Android devices
	if strings.Contains(ua, "android") {
		if config.AndroidUrl != "" {
			return config.AndroidUrl
		}
	}

	// 3. Default URL for all other cases
	return config.DefaultUrl
}

// DetectPlatform returns the platform type
func (s *SmartLink) DetectPlatform(userAgent string) string {
	ua := strings.ToLower(userAgent)

	if strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad") {
		return "ios"
	}
	if strings.Contains(ua, "android") {
		return "android"
	}
	if strings.Contains(ua, "windows") {
		return "windows"
	}
	if strings.Contains(ua, "macintosh") || strings.Contains(ua, "mac os") {
		return "macos"
	}
	if strings.Contains(ua, "linux") {
		return "linux"
	}

	return "unknown"
}

// IsBot checks if user agent is a bot
func (s *SmartLink) IsBot(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	botKeywords := []string{
		"bot", "crawler", "spider", "scraper",
		"googlebot", "bingbot", "slurp", "duckduckbot",
		"baiduspider", "yandexbot", "facebookexternalhit",
		"twitterbot", "linkedinbot", "whatsapp",
	}

	for _, keyword := range botKeywords {
		if strings.Contains(ua, keyword) {
			return true
		}
	}

	return false
}
