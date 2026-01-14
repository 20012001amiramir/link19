package abuse

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// NormalizationResult contains the result of URL normalization
type NormalizationResult struct {
	Original      string   `json:"original"`
	Normalized    string   `json:"normalized"`
	Scheme        string   `json:"scheme"`
	Host          string   `json:"host"`
	HostPunycode  string   `json:"host_punycode,omitempty"`
	Port          string   `json:"port,omitempty"`
	Path          string   `json:"path"`
	Query         string   `json:"query,omitempty"`
	IsIDN         bool     `json:"is_idn"`
	Warnings      []string `json:"warnings,omitempty"`
	RiskIndicators []string `json:"risk_indicators,omitempty"`
}

// Normalizer handles comprehensive URL normalization and security checks
type Normalizer struct {
	// Blocked schemes that should never be allowed
	blockedSchemes map[string]bool
	// Zero-width and invisible characters to strip
	invisibleChars []string
	// Confusable character mappings (homoglyphs)
	confusables map[rune]rune
}

// NewNormalizer creates a new URL normalizer with security defaults
func NewNormalizer() *Normalizer {
	return &Normalizer{
		blockedSchemes: map[string]bool{
			"javascript": true,
			"data":       true,
			"file":       true,
			"vbscript":   true,
			"about":      true,
			"intent":     true,
			"tg":         true,
			"tel":        true,
			"sms":        true,
			"mailto":     true,
			"ftp":        true,
			"sftp":       true,
			"ssh":        true,
			"git":        true,
		},
		invisibleChars: []string{
			"\u200B", // Zero-width space
			"\u200C", // Zero-width non-joiner
			"\u200D", // Zero-width joiner
			"\uFEFF", // BOM
			"\u00AD", // Soft hyphen
			"\u2060", // Word joiner
			"\u180E", // Mongolian vowel separator
			"\u2028", // Line separator
			"\u2029", // Paragraph separator
		},
		confusables: buildConfusablesMap(),
	}
}

// Normalize performs comprehensive URL normalization with security checks
func (n *Normalizer) Normalize(rawURL string) (*NormalizationResult, error) {
	result := &NormalizationResult{
		Original:       rawURL,
		Warnings:       []string{},
		RiskIndicators: []string{},
	}

	// 1. Strip invisible characters
	cleaned := n.stripInvisibleChars(rawURL)
	if cleaned != rawURL {
		result.Warnings = append(result.Warnings, "invisible_chars_removed")
	}

	// 2. Trim whitespace
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return nil, fmt.Errorf("URL is empty")
	}

	// 3. Check for CRLF injection
	if n.hasCRLFInjection(cleaned) {
		return nil, fmt.Errorf("URL contains CRLF injection attempt")
	}

	// 4. Check for RTL override attack
	if n.hasRTLOverride(cleaned) {
		return nil, fmt.Errorf("URL contains RTL override characters")
	}

	// 5. Normalize scheme
	cleaned = n.normalizeScheme(cleaned)

	// 6. Parse URL
	parsedURL, err := url.Parse(cleaned)
	if err != nil {
		return nil, fmt.Errorf("invalid URL format: %w", err)
	}

	// 7. Validate scheme
	scheme := strings.ToLower(parsedURL.Scheme)
	if scheme == "" {
		// Auto-add https if no scheme
		cleaned = "https://" + cleaned
		parsedURL, err = url.Parse(cleaned)
		if err != nil {
			return nil, fmt.Errorf("invalid URL after adding scheme: %w", err)
		}
		scheme = "https"
		result.Warnings = append(result.Warnings, "scheme_added")
	}

	// Check for blocked schemes
	if n.blockedSchemes[scheme] {
		return nil, fmt.Errorf("URL scheme '%s' is not allowed", scheme)
	}

	// Only allow http/https
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("URL scheme must be http or https, got '%s'", scheme)
	}

	result.Scheme = scheme
	parsedURL.Scheme = scheme

	// 8. Check for userinfo (credential in URL)
	if parsedURL.User != nil {
		username := parsedURL.User.Username()
		if username != "" {
			return nil, fmt.Errorf("URL with userinfo (credentials) is not allowed: potential spoofing")
		}
	}

	// 9. Validate and normalize host
	if parsedURL.Host == "" {
		return nil, fmt.Errorf("URL must include a valid host")
	}

	host, port, err := n.parseHostPort(parsedURL.Host)
	if err != nil {
		return nil, err
	}

	// 10. Handle IDN (Internationalized Domain Names)
	asciiHost, err := idna.ToASCII(host)
	if err == nil && asciiHost != host {
		result.IsIDN = true
		result.HostPunycode = asciiHost

		// Check for potential homograph attack
		if n.isPotentialHomograph(host) {
			result.RiskIndicators = append(result.RiskIndicators, "potential_homograph")
		}
	}

	// 11. Lowercase and store host
	host = strings.ToLower(host)
	result.Host = host
	result.Port = port

	// Reconstruct host with port if non-default
	finalHost := host
	if port != "" && !n.isDefaultPort(scheme, port) {
		finalHost = host + ":" + port
	}
	parsedURL.Host = finalHost

	// 12. Normalize path
	path := n.normalizePath(parsedURL.Path)
	if path == "" {
		path = "/"
	}
	result.Path = path
	parsedURL.Path = path

	// 13. Normalize query string (sort params, remove tracking)
	if parsedURL.RawQuery != "" {
		result.Query = n.normalizeQuery(parsedURL.RawQuery)
		parsedURL.RawQuery = result.Query
	}

	// 14. Remove fragment (not needed for server-side)
	parsedURL.Fragment = ""

	// 15. Construct final normalized URL
	result.Normalized = parsedURL.String()

	return result, nil
}

// stripInvisibleChars removes zero-width and invisible characters
func (n *Normalizer) stripInvisibleChars(s string) string {
	result := s
	for _, char := range n.invisibleChars {
		result = strings.ReplaceAll(result, char, "")
	}
	return result
}

// hasCRLFInjection checks for CRLF injection attempts
func (n *Normalizer) hasCRLFInjection(s string) bool {
	// Check for literal CRLF
	if strings.Contains(s, "\r") || strings.Contains(s, "\n") {
		return true
	}

	// Check for URL-encoded CRLF
	sLower := strings.ToLower(s)
	if strings.Contains(sLower, "%0d") || strings.Contains(sLower, "%0a") {
		return true
	}
	if strings.Contains(sLower, "%0D") || strings.Contains(sLower, "%0A") {
		return true
	}

	// Check for double-encoded CRLF
	if strings.Contains(sLower, "%250d") || strings.Contains(sLower, "%250a") {
		return true
	}

	return false
}

// hasRTLOverride checks for Right-to-Left override characters
func (n *Normalizer) hasRTLOverride(s string) bool {
	for _, r := range s {
		// RTL override, LTR override, Pop direction
		if r == '\u202E' || r == '\u202D' || r == '\u202C' {
			return true
		}
		// RTL embedding, LTR embedding
		if r == '\u202B' || r == '\u202A' {
			return true
		}
	}
	return false
}

// normalizeScheme handles scheme normalization
func (n *Normalizer) normalizeScheme(s string) string {
	// Handle case-insensitive schemes
	schemeRegex := regexp.MustCompile(`(?i)^(https?)(://)`)
	s = schemeRegex.ReplaceAllStringFunc(s, strings.ToLower)

	// Handle defanged URLs (hxxp:// -> http://)
	s = regexp.MustCompile(`(?i)^hxxps?://`).ReplaceAllStringFunc(s, func(m string) string {
		return strings.Replace(strings.Replace(strings.ToLower(m), "xx", "tt", 1), "XX", "TT", 1)
	})

	return s
}

// parseHostPort extracts host and port from host:port string
func (n *Normalizer) parseHostPort(hostPort string) (string, string, error) {
	// Handle IPv6 addresses
	if strings.HasPrefix(hostPort, "[") {
		idx := strings.LastIndex(hostPort, "]")
		if idx == -1 {
			return "", "", fmt.Errorf("invalid IPv6 address format")
		}
		host := hostPort[1:idx]
		port := ""
		if idx+1 < len(hostPort) && hostPort[idx+1] == ':' {
			port = hostPort[idx+2:]
		}
		return "[" + host + "]", port, nil
	}

	// Handle regular host:port
	if strings.Contains(hostPort, ":") {
		parts := strings.SplitN(hostPort, ":", 2)
		return parts[0], parts[1], nil
	}

	return hostPort, "", nil
}

// isDefaultPort checks if port is default for scheme
func (n *Normalizer) isDefaultPort(scheme, port string) bool {
	return (scheme == "http" && port == "80") ||
		(scheme == "https" && port == "443")
}

// normalizePath normalizes URL path
func (n *Normalizer) normalizePath(path string) string {
	if path == "" {
		return "/"
	}

	// Remove duplicate slashes
	path = regexp.MustCompile(`/+`).ReplaceAllString(path, "/")

	// Remove trailing slash (except for root)
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}

	return path
}

// normalizeQuery normalizes query string
func (n *Normalizer) normalizeQuery(query string) string {
	values, err := url.ParseQuery(query)
	if err != nil {
		return query
	}

	// Remove common tracking parameters
	trackingParams := []string{
		"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content",
		"fbclid", "gclid", "msclkid", "ref", "affiliate_id", "_ga", "__hsfp",
		"__hssc", "__hstc", "hsCtaTracking", "mc_cid", "mc_eid",
	}
	for _, param := range trackingParams {
		values.Del(param)
	}

	return values.Encode()
}

// isPotentialHomograph checks for homograph attack indicators
func (n *Normalizer) isPotentialHomograph(host string) bool {
	// Check if mixing scripts (Latin + Cyrillic, Latin + Greek, etc.)
	scripts := make(map[string]bool)
	for _, r := range host {
		if r == '.' || r == '-' {
			continue
		}
		if unicode.Is(unicode.Latin, r) {
			scripts["latin"] = true
		} else if unicode.Is(unicode.Cyrillic, r) {
			scripts["cyrillic"] = true
		} else if unicode.Is(unicode.Greek, r) {
			scripts["greek"] = true
		}
	}
	return len(scripts) > 1
}

// NormalizeToCanonical returns a canonical form for comparison
// This normalizes the host to punycode for consistent matching
func (n *Normalizer) NormalizeToCanonical(rawURL string) (string, error) {
	result, err := n.Normalize(rawURL)
	if err != nil {
		return "", err
	}

	// If it's an IDN, use punycode for the canonical form
	if result.IsIDN && result.HostPunycode != "" {
		parsedURL, err := url.Parse(result.Normalized)
		if err != nil {
			return "", err
		}

		// Replace host with punycode version
		port := result.Port
		if port != "" && !n.isDefaultPort(result.Scheme, port) {
			parsedURL.Host = result.HostPunycode + ":" + port
		} else {
			parsedURL.Host = result.HostPunycode
		}

		return parsedURL.String(), nil
	}

	return result.Normalized, nil
}

// ExtractDomain extracts the domain from a URL
func (n *Normalizer) ExtractDomain(rawURL string) (string, error) {
	result, err := n.Normalize(rawURL)
	if err != nil {
		return "", err
	}
	return result.Host, nil
}

// buildConfusablesMap builds a map of confusable characters
func buildConfusablesMap() map[rune]rune {
	return map[rune]rune{
		// Cyrillic -> Latin
		'\u0430': 'a', // Cyrillic a
		'\u0435': 'e', // Cyrillic e
		'\u043E': 'o', // Cyrillic o (lowercase)
		'\u041E': 'O', // Cyrillic O (uppercase)
		'\u0440': 'p', // Cyrillic r -> p
		'\u0441': 'c', // Cyrillic c
		'\u0445': 'x', // Cyrillic x
		'\u0443': 'y', // Cyrillic y
		'\u0456': 'i', // Cyrillic i
		'\u0410': 'A', // Cyrillic A
		'\u0412': 'B', // Cyrillic B
		'\u0415': 'E', // Cyrillic E
		'\u041A': 'K', // Cyrillic K
		'\u041C': 'M', // Cyrillic M
		'\u041D': 'H', // Cyrillic H
		'\u0420': 'P', // Cyrillic P
		'\u0421': 'C', // Cyrillic C
		'\u0422': 'T', // Cyrillic T
		'\u0425': 'X', // Cyrillic X

		// Greek -> Latin
		'\u03B1': 'a', // Greek alpha
		'\u03BF': 'o', // Greek omicron
		'\u03B5': 'e', // Greek epsilon
		'\u03B9': 'i', // Greek iota

		// Common lookalikes
		'\u0131': 'i', // Dotless i
		'\u0300': '`', // Combining grave
	}
}

// NormalizeAlias normalizes a user alias for comparison
// Converts confusable characters and normalizes
func (n *Normalizer) NormalizeAlias(alias string) string {
	var result strings.Builder
	for _, r := range strings.ToLower(alias) {
		if replacement, ok := n.confusables[r]; ok {
			result.WriteRune(replacement)
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

// ValidateURLSecurity performs security checks on a URL
// Returns a list of security concerns (empty if safe)
func (n *Normalizer) ValidateURLSecurity(rawURL string) ([]string, error) {
	result, err := n.Normalize(rawURL)
	if err != nil {
		return nil, err
	}

	concerns := make([]string, 0)
	concerns = append(concerns, result.Warnings...)
	concerns = append(concerns, result.RiskIndicators...)

	// Additional checks
	if result.IsIDN {
		concerns = append(concerns, "internationalized_domain")
	}

	// Check for suspicious TLDs
	suspiciousTLDs := []string{".tk", ".ml", ".ga", ".cf", ".gq", ".xyz", ".top", ".work", ".click"}
	for _, tld := range suspiciousTLDs {
		if strings.HasSuffix(result.Host, tld) {
			concerns = append(concerns, "suspicious_tld")
			break
		}
	}

	// Check for IP address as host
	if n.isIPAddress(result.Host) {
		concerns = append(concerns, "ip_address_host")
	}

	return concerns, nil
}

// isIPAddress checks if host is an IP address
func (n *Normalizer) isIPAddress(host string) bool {
	// Simple check for IPv4
	ipv4Regex := regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
	if ipv4Regex.MatchString(host) {
		return true
	}

	// IPv6 (enclosed in brackets)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return true
	}

	return false
}
