package shortener

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Reserved aliases that cannot be used as short codes
var reservedAliases = map[string]bool{
	// === SYSTEM ROUTES (may conflict with app routes) ===
	"api": true, "admin": true, "login": true, "logout": true, "register": true,
	"auth": true, "oauth": true, "webhook": true, "webhooks": true, "callback": true,
	"health": true, "healthz": true, "ready": true, "readyz": true, "live": true, "livez": true,
	"ping": true, "pong": true, "status": true, "metrics": true, "stats": true,
	"static": true, "assets": true, "public": true, "css": true, "js": true,
	"img": true, "images": true, "fonts": true, "media": true,
	"favicon": true, "robots": true, "sitemap": true, "manifest": true,
	".well-known": true, "well-known": true, "acme-challenge": true,
	"report": true, "abuse": true, "warning": true, "blocked": true, "unsafe": true,
	"docs": true, "doc": true, "documentation": true, "help": true,
	"pricing": true, "plans": true, "billing": true, "subscribe": true,
	"settings": true, "config": true, "configure": true, "preferences": true,
	"dashboard": true, "panel": true, "console": true, "portal": true,
	"signup": true, "signin": true, "signout": true, "sign-up": true, "sign-in": true,
	"profile": true, "user": true, "users": true, "me": true, "my": true,
	"app": true, "apps": true, "download": true, "install": true,
	"about": true, "contact": true, "privacy": true, "terms": true, "tos": true,
	"faq": true, "blog": true, "news": true, "updates": true,
	"search": true, "find": true, "explore": true,
	"home": true, "index": true, "main": true, "root": true,
	"error": true, "404": true, "500": true, "403": true,
	"new": true, "create": true, "edit": true, "delete": true, "remove": true,
	"shorten": true, "short": true, "link": true, "links": true, "url": true,
	"redirect": true, "r": true, "go": true, "to": true,

	// === BRAND PROTECTION - GLOBAL ===
	"telegram": true, "paypal": true, "google": true, "apple": true,
	"microsoft": true, "amazon": true, "facebook": true, "meta": true,
	"instagram": true, "twitter": true, "x": true, "tiktok": true,
	"youtube": true, "whatsapp": true, "linkedin": true, "pinterest": true,
	"netflix": true, "spotify": true, "discord": true, "snapchat": true,
	"twitch": true, "reddit": true, "github": true, "gitlab": true,
	"dropbox": true, "zoom": true, "slack": true, "steam": true,
	"ebay": true, "etsy": true, "shopify": true, "stripe": true,
	"coinbase": true, "binance": true, "kraken": true, "metamask": true,
	"visa": true, "mastercard": true, "amex": true, "chase": true,
	"wellsfargo": true, "bankofamerica": true, "citibank": true,
	"openai": true, "chatgpt": true, "anthropic": true, "claude": true,

	// === BRAND PROTECTION - RUSSIAN ===
	"vk": true, "vkontakte": true, "sberbank": true, "sber": true,
	"tinkoff": true, "tbank": true, "yandex": true, "ya": true,
	"ozon": true, "wildberries": true, "wb": true,
	"avito": true, "aliexpress": true, "joom": true,
	"gosuslugi": true, "nalog": true, "mos": true, "esia": true,
	"mail": true, "mailru": true, "rambler": true,
	"alfa": true, "alfabank": true, "vtb": true, "raiffeisen": true,
	"qiwi": true, "yoomoney": true, "webmoney": true,
	"mts": true, "beeline": true, "megafon": true, "tele2": true,
	"rutube": true, "dzen": true, "zen": true,

	// === DANGEROUS WORDS - CREDENTIALS/SECURITY ===
	"support": true, "support-team": true, "helpdesk": true,
	"security": true, "security-team": true, "security-alert": true,
	"verify": true, "verification": true, "verified": true, "unverified": true,
	"confirm": true, "confirmation": true, "confirmed": true,
	"validate": true, "validation": true,
	"update": true, "upgrade": true, "migration": true,
	"password": true, "passwd": true, "pwd": true, "pass": true,
	"reset": true, "recovery": true, "recover": true, "restore": true,
	"account": true, "accounts": true, "myaccount": true, "my-account": true,
	"payment": true, "payments": true, "pay": true,
	"invoice": true, "invoices": true, "receipt": true,
	"wallet": true, "wallets": true,
	"crypto": true, "cryptocurrency": true, "blockchain": true,
	"bitcoin": true, "btc": true, "ethereum": true, "eth": true, "usdt": true,
	"bank": true, "banking": true, "onlinebank": true, "netbank": true,
	"card": true, "cards": true, "creditcard": true, "debitcard": true,
	"authenticate": true,

	// === DANGEROUS WORDS - URGENCY/ACTION ===
	"urgent": true, "urgently": true, "asap": true, "immediately": true,
	"alert": true, "alerts": true, "caution": true,
	"suspended": true, "suspension": true, "suspend": true,
	"locked": true, "lock": true, "unlock": true, "unlocked": true,
	"limited": true, "limit": true, "limitation": true,
	"restricted": true, "restrict": true, "restriction": true,
	"action": true, "action-required": true, "actionrequired": true,
	"required": true, "mandatory": true, "must": true,
	"expire": true, "expired": true, "expiring": true, "expiration": true,
	"deadline": true, "final": true, "last": true, "lastchance": true,
	"important": true, "critical": true, "attention": true,

	// === DANGEROUS WORDS - REWARDS/SCAMS ===
	"bonus": true, "bonuses": true,
	"gift": true, "gifts": true, "giftcard": true, "giveaway": true,
	"prize": true, "prizes": true, "winner": true, "won": true, "win": true,
	"free": true, "freebie": true,
	"promo": true, "promotion": true, "promotional": true, "offer": true,
	"deal": true, "deals": true, "discount": true, "sale": true,
	"reward": true, "rewards": true, "cashback": true,
	"refund": true, "refunds": true, "compensation": true,
	"lottery": true, "lucky": true, "jackpot": true,

	// === DANGEROUS WORDS - OFFICIAL SOUNDING ===
	"official": true, "officially": true,
	"secure": true, "secured": true, "safe": true, "safety": true,
	"trusted": true, "authentic": true, "legitimate": true,
	"real": true, "original": true, "genuine": true, "true": true,
	"gov": true, "government": true, "federal": true, "state": true,
	"tax": true, "taxes": true, "irs": true, "fns": true,
	"police": true, "court": true, "legal": true, "law": true,
	"notification": true, "notice": true, "announcement": true,
	"system": true, "service": true, "services": true,
	"team": true, "staff": true, "administrator": true,
}

// Homoglyph mappings for normalization
var homoglyphMap = map[rune]rune{
	// Cyrillic -> Latin (commonly confused)
	'а': 'a', // Cyrillic a
	'е': 'e', // Cyrillic e
	'о': 'o', // Cyrillic o
	'р': 'p', // Cyrillic r -> p
	'с': 'c', // Cyrillic c
	'х': 'x', // Cyrillic x
	'у': 'y', // Cyrillic y
	'і': 'i', // Cyrillic i (Ukrainian)
	'А': 'A', // Cyrillic A
	'В': 'B', // Cyrillic B
	'Е': 'E', // Cyrillic E
	'К': 'K', // Cyrillic K
	'М': 'M', // Cyrillic M
	'Н': 'H', // Cyrillic H
	'О': 'O', // Cyrillic O
	'Р': 'P', // Cyrillic P
	'С': 'C', // Cyrillic C
	'Т': 'T', // Cyrillic T
	'Х': 'X', // Cyrillic X

	// Greek -> Latin
	'α': 'a', // Greek alpha
	'ο': 'o', // Greek omicron
	'ε': 'e', // Greek epsilon
	'ι': 'i', // Greek iota

	// Number lookalikes
	'0': 'o',
	'1': 'l',
	'3': 'e',
	'4': 'a',
	'5': 's',
	'8': 'b',

	// Special characters
	'ı': 'i', // Dotless i
}

// Validator handles URL validation
type Validator struct {
	maxLength int
	schemes   []string
}

// NewValidator creates a new validator with defaults
func NewValidator() *Validator {
	return &Validator{
		maxLength: 2048, // Max URL length
		schemes:   []string{"http", "https"},
	}
}

// ValidateURL validates a URL string
func (v *Validator) ValidateURL(rawURL string) error {
	// Check if empty
	if strings.TrimSpace(rawURL) == "" {
		return fmt.Errorf("URL cannot be empty")
	}

	// Check length
	if len(rawURL) > v.maxLength {
		return fmt.Errorf("URL too long (max %d characters)", v.maxLength)
	}

	// Check for malformed URL patterns before parsing
	if err := v.checkMalformedURL(rawURL); err != nil {
		return err
	}

	// Parse URL
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL format: %w", err)
	}

	// Check scheme
	if parsedURL.Scheme == "" {
		return fmt.Errorf("URL must include scheme (http:// or https://)")
	}

	validScheme := false
	for _, scheme := range v.schemes {
		if parsedURL.Scheme == scheme {
			validScheme = true
			break
		}
	}
	if !validScheme {
		return fmt.Errorf("URL scheme must be http or https")
	}

	// Check host
	if parsedURL.Host == "" {
		return fmt.Errorf("URL must include a valid host")
	}

	// Validate host doesn't contain protocol-like patterns
	if err := v.validateHost(parsedURL.Host); err != nil {
		return err
	}

	// Check for localhost/internal IPs in production (optional security)
	if v.isLocalhost(parsedURL.Host) {
		return fmt.Errorf("localhost URLs are not allowed")
	}

	return nil
}

// checkMalformedURL checks for common URL malformation patterns
func (v *Validator) checkMalformedURL(rawURL string) error {
	// Check for duplicate protocols (e.g., https://https://, http://http://)
	duplicateProtocolRegex := regexp.MustCompile(`(?i)^(https?://)\s*(https?:)`)
	if duplicateProtocolRegex.MatchString(rawURL) {
		return fmt.Errorf("URL contains duplicate protocol scheme")
	}

	// Check for protocol in the middle of URL (e.g., example.com/https://bad.com)
	multiProtocolRegex := regexp.MustCompile(`(?i)(https?://).*?(https?://)`)
	if multiProtocolRegex.MatchString(rawURL) {
		return fmt.Errorf("URL contains multiple protocol schemes")
	}

	// Check for malformed protocol (e.g., htp://, htps://, http:/, https:/)
	malformedProtocolRegex := regexp.MustCompile(`(?i)^(htps?|htp)://?[^/]`)
	if malformedProtocolRegex.MatchString(rawURL) {
		return fmt.Errorf("URL contains malformed protocol scheme")
	}

	// Check for missing slash after protocol (e.g., https:example.com)
	missingSlaslashRegex := regexp.MustCompile(`(?i)^https?:[^/]`)
	if missingSlaslashRegex.MatchString(rawURL) {
		return fmt.Errorf("URL protocol must be followed by //")
	}

	return nil
}

// validateHost checks that the host is valid and doesn't contain suspicious patterns
func (v *Validator) validateHost(host string) error {
	hostLower := strings.ToLower(host)

	// Host should not contain protocol-like strings
	if strings.Contains(hostLower, "http:") || strings.Contains(hostLower, "https:") {
		return fmt.Errorf("invalid host: contains protocol scheme")
	}

	// Host should not contain multiple colons (except for IPv6 or port)
	colonCount := strings.Count(host, ":")
	if colonCount > 1 && !strings.Contains(host, "[") {
		return fmt.Errorf("invalid host format")
	}

	// Host should have at least one dot (unless localhost, which is blocked separately)
	hostWithoutPort := strings.Split(host, ":")[0]
	if !strings.Contains(hostWithoutPort, ".") && hostWithoutPort != "localhost" {
		return fmt.Errorf("invalid host: must be a valid domain name")
	}

	// Check for empty domain parts (e.g., "example..com")
	if strings.Contains(host, "..") {
		return fmt.Errorf("invalid host: contains empty domain part")
	}

	return nil
}

// NormalizeURL normalizes a URL (adds scheme if missing, lowercases domain)
func (v *Validator) NormalizeURL(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)

	// Check for protocol-like pattern anywhere in the string before adding scheme
	hasProtocol := regexp.MustCompile(`(?i)^https?://`).MatchString(rawURL)
	containsProtocol := regexp.MustCompile(`(?i)https?://`).MatchString(rawURL)

	// If URL doesn't start with protocol but contains one inside, it's malformed
	if !hasProtocol && containsProtocol {
		return "", fmt.Errorf("URL contains misplaced protocol scheme")
	}

	// Add scheme if missing
	if !hasProtocol {
		rawURL = "https://" + rawURL
	}

	// Validate the URL for common issues
	if err := v.checkMalformedURL(rawURL); err != nil {
		return "", err
	}

	// Parse and validate
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	// Validate host
	if err := v.validateHost(parsedURL.Host); err != nil {
		return "", err
	}

	// Lowercase the host
	parsedURL.Host = strings.ToLower(parsedURL.Host)

	return parsedURL.String(), nil
}

// IsValidCustomShortCode validates custom short codes
func (v *Validator) IsValidCustomShortCode(code string) error {
	if len(code) < 3 {
		return fmt.Errorf("custom short code must be at least 3 characters")
	}
	if len(code) > 20 {
		return fmt.Errorf("custom short code must be at most 20 characters")
	}

	// Check for mixed scripts (potential homograph attack)
	if hasMixedScripts(code) {
		return fmt.Errorf("custom short code cannot mix different character sets (e.g., Latin and Cyrillic)")
	}

	// Only allow alphanumeric, dash, and underscore (ASCII only for safety)
	for _, char := range code {
		if !((char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '-' || char == '_') {
			return fmt.Errorf("custom short code can only contain ASCII letters, numbers, dashes, and underscores")
		}
	}

	// Normalize the code (handle homoglyphs) before checking reserved words
	normalized := normalizeAlias(code)

	// Check against reserved words using both original and normalized forms
	lowerCode := strings.ToLower(code)
	if reservedAliases[lowerCode] {
		return fmt.Errorf("'%s' is a reserved word and cannot be used", code)
	}
	if reservedAliases[normalized] && normalized != lowerCode {
		return fmt.Errorf("'%s' is too similar to a reserved word and cannot be used", code)
	}

	// Check for brand impersonation patterns (e.g., "g00gle", "paypa1")
	if isBrandImpersonation(normalized) {
		return fmt.Errorf("this short code appears to impersonate a known brand")
	}

	return nil
}

// normalizeAlias converts homoglyphs to their ASCII equivalents
func normalizeAlias(alias string) string {
	var result strings.Builder
	for _, r := range strings.ToLower(alias) {
		if replacement, ok := homoglyphMap[r]; ok {
			result.WriteRune(replacement)
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

// hasMixedScripts detects if a string contains characters from multiple scripts
func hasMixedScripts(s string) bool {
	hasLatin := false
	hasCyrillic := false
	hasGreek := false

	for _, r := range s {
		if r == '-' || r == '_' || (r >= '0' && r <= '9') {
			continue
		}
		if unicode.Is(unicode.Latin, r) {
			hasLatin = true
		} else if unicode.Is(unicode.Cyrillic, r) {
			hasCyrillic = true
		} else if unicode.Is(unicode.Greek, r) {
			hasGreek = true
		}
	}

	// Count how many scripts are present
	count := 0
	if hasLatin {
		count++
	}
	if hasCyrillic {
		count++
	}
	if hasGreek {
		count++
	}

	return count > 1
}

// isBrandImpersonation checks if normalized alias matches known brand patterns
func isBrandImpersonation(normalized string) bool {
	// Known brand patterns that might be impersonated with number substitutions
	// These are high-value targets for phishing attacks
	brandPatterns := []string{
		// Global tech
		"google", "paypal", "amazon", "apple", "microsoft",
		"facebook", "instagram", "telegram", "whatsapp", "tiktok",
		"youtube", "twitter", "linkedin", "netflix", "spotify",
		"discord", "github", "dropbox", "zoom", "slack",
		"openai", "chatgpt", "anthropic",

		// Russian services
		"sberbank", "tinkoff", "yandex", "vkontakte", "gosuslugi",
		"alfa", "vtb", "ozon", "wildberries", "avito",

		// Financial
		"visa", "mastercard", "coinbase", "binance", "metamask",
		"stripe", "chase", "wellsfargo", "bankofamerica",
	}

	for _, brand := range brandPatterns {
		// Check if normalized form matches brand
		if normalized == brand {
			return true
		}
		// Check if it contains the brand as substring (e.g., "google-support")
		if strings.Contains(normalized, brand) {
			return true
		}
	}

	return false
}

// isLocalhost checks if host is localhost or internal IP
func (v *Validator) isLocalhost(host string) bool {
	host = strings.ToLower(host)
	host = strings.Split(host, ":")[0] // Remove port if present

	localHosts := []string{
		"localhost",
		"127.0.0.1",
		"0.0.0.0",
		"::1",
	}

	for _, local := range localHosts {
		if host == local {
			return true
		}
	}

	// Check for private IP ranges (basic check)
	if strings.HasPrefix(host, "192.168.") ||
		strings.HasPrefix(host, "10.") ||
		strings.HasPrefix(host, "172.16.") {
		return true
	}

	return false
}

// SanitizeURL removes tracking parameters and normalizes URL
func (v *Validator) SanitizeURL(rawURL string) (string, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	// Remove common tracking parameters (optional feature)
	trackingParams := []string{
		"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content",
		"fbclid", "gclid", "msclkid",
	}

	query := parsedURL.Query()
	for _, param := range trackingParams {
		query.Del(param)
	}

	parsedURL.RawQuery = query.Encode()
	return parsedURL.String(), nil
}
