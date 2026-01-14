package sources

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// PhishTank provides integration with PhishTank's phishing URL database
// Free database of verified phishing URLs
type PhishTank struct {
	mu           sync.RWMutex
	urlHashes    map[string]PhishTankEntry // SHA256 of normalized URL -> entry
	domainHashes map[string][]string       // domain -> list of url hashes
	lastLoad     time.Time
	etag         string
	version      int
	client       *http.Client
	apiKey       string // Optional API key for higher rate limits
}

// PhishTankEntry represents a single phishing URL entry
type PhishTankEntry struct {
	PhishID       int64     `json:"phish_id"`
	URL           string    `json:"url"`
	Target        string    `json:"target"`        // Brand being impersonated
	SubmissionTime time.Time `json:"submission_time"`
	Verified      bool      `json:"verified"`
	Online        bool      `json:"online"`
}

// PhishTankAPIResponse represents the JSON response from PhishTank
type phishTankAPIEntry struct {
	PhishID        json.Number `json:"phish_id"`
	URL            string      `json:"url"`
	PhishDetailURL string      `json:"phish_detail_url"`
	SubmissionTime string      `json:"submission_time"`
	Verified       string      `json:"verified"`
	VerifiedAt     string      `json:"verified_at"`
	Online         string      `json:"online"`
	Target         string      `json:"target"`
}

// PhishTank database download URL (requires API key for full access)
// Free tier: online_valid.json.gz (verified online phishes only)
const phishTankOnlineURL = "http://data.phishtank.com/data/online-valid.json.gz"

// NewPhishTank creates a new PhishTank blocklist
func NewPhishTank(apiKey string) *PhishTank {
	return &PhishTank{
		urlHashes:    make(map[string]PhishTankEntry),
		domainHashes: make(map[string][]string),
		apiKey:       apiKey,
		client: &http.Client{
			Timeout: 120 * time.Second, // Large timeout for bulk download
		},
	}
}

// LoadFromRemote fetches the latest PhishTank database
// Returns true if the list was updated
func (p *PhishTank) LoadFromRemote(ctx context.Context) (bool, error) {
	url := phishTankOnlineURL
	if p.apiKey != "" {
		url = fmt.Sprintf("http://data.phishtank.com/data/%s/online-valid.json.gz", p.apiKey)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "phishtank/link19")

	// Use ETag for conditional requests
	p.mu.RLock()
	if p.etag != "" {
		req.Header.Set("If-None-Match", p.etag)
	}
	p.mu.RUnlock()

	resp, err := p.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("failed to fetch PhishTank database: %w", err)
	}
	defer resp.Body.Close()

	// Not modified
	if resp.StatusCode == http.StatusNotModified {
		return false, nil
	}

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Decompress gzip
	gzReader, err := gzip.NewReader(resp.Body)
	if err != nil {
		return false, fmt.Errorf("failed to create gzip reader: %w", err)
	}
	defer gzReader.Close()

	// Limit read size to prevent memory issues (100MB max)
	limitedReader := io.LimitReader(gzReader, 100*1024*1024)

	// Parse JSON
	var entries []phishTankAPIEntry
	decoder := json.NewDecoder(limitedReader)
	if err := decoder.Decode(&entries); err != nil {
		return false, fmt.Errorf("failed to parse PhishTank JSON: %w", err)
	}

	// Process entries
	newURLHashes := make(map[string]PhishTankEntry)
	newDomainHashes := make(map[string][]string)

	for _, apiEntry := range entries {
		// Parse phish ID
		phishID, _ := apiEntry.PhishID.Int64()

		// Parse submission time
		submissionTime, _ := time.Parse("2006-01-02T15:04:05-07:00", apiEntry.SubmissionTime)

		// Normalize URL and create hash
		normalizedURL := normalizeURLForHash(apiEntry.URL)
		urlHash := hashURL(normalizedURL)

		entry := PhishTankEntry{
			PhishID:        phishID,
			URL:            apiEntry.URL,
			Target:         apiEntry.Target,
			SubmissionTime: submissionTime,
			Verified:       apiEntry.Verified == "yes",
			Online:         apiEntry.Online == "yes",
		}

		// Only store verified online phishes
		if entry.Verified && entry.Online {
			newURLHashes[urlHash] = entry

			// Also index by domain
			domain := extractDomainFromURL(apiEntry.URL)
			if domain != "" {
				newDomainHashes[domain] = append(newDomainHashes[domain], urlHash)
			}
		}
	}

	// Validate we got entries
	if len(newURLHashes) < 100 {
		return false, fmt.Errorf("PhishTank database too small (%d entries), keeping current", len(newURLHashes))
	}

	// Update atomically
	p.mu.Lock()
	p.urlHashes = newURLHashes
	p.domainHashes = newDomainHashes
	p.etag = resp.Header.Get("ETag")
	p.lastLoad = time.Now()
	p.version++
	p.mu.Unlock()

	return true, nil
}

// IsPhishing checks if a URL is in the PhishTank database
func (p *PhishTank) IsPhishing(rawURL string) (bool, *PhishTankEntry) {
	normalizedURL := normalizeURLForHash(rawURL)
	urlHash := hashURL(normalizedURL)

	p.mu.RLock()
	defer p.mu.RUnlock()

	if entry, exists := p.urlHashes[urlHash]; exists {
		return true, &entry
	}
	return false, nil
}

// IsDomainPhishing checks if any URL from this domain is in PhishTank
func (p *PhishTank) IsDomainPhishing(domain string) (bool, int, string) {
	domain = strings.ToLower(domain)

	p.mu.RLock()
	defer p.mu.RUnlock()

	if hashes, exists := p.domainHashes[domain]; exists {
		// Get the target of the first entry for context
		target := ""
		if len(hashes) > 0 {
			if entry, ok := p.urlHashes[hashes[0]]; ok {
				target = entry.Target
			}
		}
		return true, len(hashes), target
	}
	return false, 0, ""
}

// GetEntryCount returns the number of entries in the database
func (p *PhishTank) GetEntryCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.urlHashes)
}

// GetDomainCount returns the number of unique domains
func (p *PhishTank) GetDomainCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.domainHashes)
}

// GetLastLoadTime returns when the database was last loaded
func (p *PhishTank) GetLastLoadTime() time.Time {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.lastLoad
}

// GetVersion returns the current version number
func (p *PhishTank) GetVersion() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.version
}

// HashURLForLookup creates a hash that can be used for lookups
// Exposed for testing and external caching
func HashURLForLookup(url string) string {
	normalized := normalizeURLForHash(url)
	hash := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(hash[:])
}
