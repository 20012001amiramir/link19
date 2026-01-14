package sources

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ShortenerBlocklist manages a list of known URL shortener domains
// to detect and block nested shortener chains
type ShortenerBlocklist struct {
	mu       sync.RWMutex
	domains  map[string]bool
	lastLoad time.Time
	etag     string
	client   *http.Client
}

// GitHub raw URL for shortener domains list
const shortenerListURL = "https://raw.githubusercontent.com/PeterDaveHello/url-shorteners/master/list"

// Default shortener domains (fallback if remote fetch fails)
var defaultShorteners = []string{
	// Major services
	"bit.ly", "bitly.com", "tinyurl.com", "t.co", "goo.gl", "ow.ly",
	"is.gd", "buff.ly", "j.mp", "lnkd.in", "db.tt", "qr.ae",
	"adf.ly", "shorte.st", "bc.vc", "po.st", "cutt.ly", "rb.gy",
	"shorturl.at", "tiny.cc", "v.gd", "clck.ru", "vk.cc", "vk.com/cc",
	"t.me", "telegra.ph",

	// Common short domains
	"short.link", "shorturl.com", "shorten.com", "shrink.com",
	"rebrand.ly", "bl.ink", "short.io", "t2mio.com", "urlzs.com",
	"lstu.fr", "kutt.it", "git.io", "amzn.to", "amzn.com",

	// Russian shorteners
	"clck.ru", "vk.cc", "u.to", "qps.ru", "reduced.to",

	// Enterprise/Social
	"fb.me", "youtu.be", "spr.ly", "mcaf.ee", "tnw.to",
	"twtr.to", "snap.as", "pin.it", "soo.gd", "s.id",

	// Potentially abused
	"tr.im", "cli.gs", "su.pr", "twurl.nl", "zi.ma",
	"url.ie", "go2l.ink", "urlshortener.nu", "tinu.be",
}

// NewShortenerBlocklist creates a new shortener blocklist
func NewShortenerBlocklist() *ShortenerBlocklist {
	bl := &ShortenerBlocklist{
		domains: make(map[string]bool),
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}

	// Load defaults immediately
	for _, domain := range defaultShorteners {
		bl.domains[strings.ToLower(domain)] = true
	}
	bl.lastLoad = time.Now()

	return bl
}

// LoadFromRemote fetches the latest shortener list from GitHub
// Returns true if the list was updated, false if unchanged (304) or error
func (bl *ShortenerBlocklist) LoadFromRemote(ctx context.Context) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", shortenerListURL, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}

	// Use ETag for conditional requests
	bl.mu.RLock()
	if bl.etag != "" {
		req.Header.Set("If-None-Match", bl.etag)
	}
	bl.mu.RUnlock()

	resp, err := bl.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("failed to fetch shortener list: %w", err)
	}
	defer resp.Body.Close()

	// Not modified
	if resp.StatusCode == http.StatusNotModified {
		return false, nil
	}

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Parse the list
	newDomains := make(map[string]bool)

	// Always include defaults
	for _, domain := range defaultShorteners {
		newDomains[strings.ToLower(domain)] = true
	}

	// Parse remote list
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		newDomains[strings.ToLower(line)] = true
	}

	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("failed to parse shortener list: %w", err)
	}

	// Validate we got a reasonable number of entries
	if len(newDomains) < len(defaultShorteners) {
		return false, fmt.Errorf("remote list too small (%d entries), keeping current list", len(newDomains))
	}

	// Update the list
	bl.mu.Lock()
	bl.domains = newDomains
	bl.etag = resp.Header.Get("ETag")
	bl.lastLoad = time.Now()
	bl.mu.Unlock()

	return true, nil
}

// IsShortener checks if a domain is a known URL shortener
func (bl *ShortenerBlocklist) IsShortener(domain string) bool {
	domain = strings.ToLower(domain)

	bl.mu.RLock()
	defer bl.mu.RUnlock()

	// Direct match
	if bl.domains[domain] {
		return true
	}

	// Check if it's a subdomain of a shortener
	// e.g., "custom.bit.ly" should match "bit.ly"
	parts := strings.Split(domain, ".")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[i:], ".")
		if bl.domains[parent] {
			return true
		}
	}

	return false
}

// IsShortenerURL checks if a URL points to a known shortener
func (bl *ShortenerBlocklist) IsShortenerURL(rawURL string) bool {
	// Extract domain from URL
	domain := extractDomainFromURL(rawURL)
	if domain == "" {
		return false
	}
	return bl.IsShortener(domain)
}

// GetDomainCount returns the number of domains in the blocklist
func (bl *ShortenerBlocklist) GetDomainCount() int {
	bl.mu.RLock()
	defer bl.mu.RUnlock()
	return len(bl.domains)
}

// GetLastLoadTime returns when the list was last loaded
func (bl *ShortenerBlocklist) GetLastLoadTime() time.Time {
	bl.mu.RLock()
	defer bl.mu.RUnlock()
	return bl.lastLoad
}

// AddDomain manually adds a domain to the blocklist
func (bl *ShortenerBlocklist) AddDomain(domain string) {
	bl.mu.Lock()
	defer bl.mu.Unlock()
	bl.domains[strings.ToLower(domain)] = true
}

// RemoveDomain removes a domain from the blocklist
func (bl *ShortenerBlocklist) RemoveDomain(domain string) {
	bl.mu.Lock()
	defer bl.mu.Unlock()
	delete(bl.domains, strings.ToLower(domain))
}

// extractDomainFromURL extracts the domain from a URL string
func extractDomainFromURL(rawURL string) string {
	// Remove protocol
	url := strings.TrimPrefix(rawURL, "https://")
	url = strings.TrimPrefix(url, "http://")

	// Remove path
	if idx := strings.Index(url, "/"); idx != -1 {
		url = url[:idx]
	}

	// Remove port
	if idx := strings.Index(url, ":"); idx != -1 {
		url = url[:idx]
	}

	// Remove userinfo
	if idx := strings.Index(url, "@"); idx != -1 {
		url = url[idx+1:]
	}

	return strings.ToLower(url)
}
