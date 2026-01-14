package sources

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// URLhaus provides integration with abuse.ch URLhaus malware URL database
// Free database of malicious URLs, updated every 5 minutes
type URLhaus struct {
	mu           sync.RWMutex
	urlHashes    map[string]URLhausEntry // SHA256 of normalized URL -> entry
	domainHashes map[string][]string     // domain -> list of url hashes
	lastLoad     time.Time
	etag         string
	version      int
	client       *http.Client
}

// URLhausEntry represents a single malware URL entry
type URLhausEntry struct {
	URLHash   string    // SHA256 of the URL
	Threat    string    // Threat type (malware_download, phishing, etc.)
	Tags      []string  // Associated tags
	AddedDate time.Time // When it was added to URLhaus
}

// URLhaus CSV download URL (online URLs only)
const urlhausCSVURL = "https://urlhaus.abuse.ch/downloads/csv_online/"

// NewURLhaus creates a new URLhaus blocklist
func NewURLhaus() *URLhaus {
	return &URLhaus{
		urlHashes:    make(map[string]URLhausEntry),
		domainHashes: make(map[string][]string),
		client: &http.Client{
			Timeout: 60 * time.Second, // Larger timeout for bulk download
		},
	}
}

// LoadFromRemote fetches the latest URLhaus database
// Returns true if the list was updated
func (u *URLhaus) LoadFromRemote(ctx context.Context) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", urlhausCSVURL, nil)
	if err != nil {
		return false, fmt.Errorf("failed to create request: %w", err)
	}

	// Accept gzip encoding
	req.Header.Set("Accept-Encoding", "gzip")

	// Use ETag for conditional requests
	u.mu.RLock()
	if u.etag != "" {
		req.Header.Set("If-None-Match", u.etag)
	}
	u.mu.RUnlock()

	resp, err := u.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("failed to fetch URLhaus database: %w", err)
	}
	defer resp.Body.Close()

	// Not modified
	if resp.StatusCode == http.StatusNotModified {
		return false, nil
	}

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Handle gzip encoding
	var reader io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		gzReader, err := gzip.NewReader(resp.Body)
		if err != nil {
			return false, fmt.Errorf("failed to create gzip reader: %w", err)
		}
		defer gzReader.Close()
		reader = gzReader
	}

	// Parse CSV
	newURLHashes := make(map[string]URLhausEntry)
	newDomainHashes := make(map[string][]string)

	csvReader := csv.NewReader(bufio.NewReader(reader))
	csvReader.Comment = '#'
	csvReader.FieldsPerRecord = -1 // Variable fields

	lineNum := 0
	for {
		record, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Skip malformed lines
			continue
		}
		lineNum++

		// Skip header or short lines
		// Format: id,dateadded,url,url_status,last_online,threat,tags,urlhaus_link,reporter
		if len(record) < 6 || record[0] == "id" {
			continue
		}

		rawURL := record[2]
		threat := record[5]

		// Normalize URL and create hash
		normalizedURL := normalizeURLForHash(rawURL)
		urlHash := hashURL(normalizedURL)

		// Parse tags if available
		var tags []string
		if len(record) > 6 && record[6] != "" {
			tags = strings.Split(record[6], ",")
		}

		// Parse date if available
		var addedDate time.Time
		if len(record) > 1 && record[1] != "" {
			addedDate, _ = time.Parse("2006-01-02 15:04:05", record[1])
		}

		entry := URLhausEntry{
			URLHash:   urlHash,
			Threat:    threat,
			Tags:      tags,
			AddedDate: addedDate,
		}

		newURLHashes[urlHash] = entry

		// Also index by domain
		domain := extractDomainFromURL(rawURL)
		if domain != "" {
			newDomainHashes[domain] = append(newDomainHashes[domain], urlHash)
		}
	}

	// Validate we got a reasonable number of entries
	if len(newURLHashes) < 100 {
		return false, fmt.Errorf("URLhaus database too small (%d entries), keeping current", len(newURLHashes))
	}

	// Update atomically
	u.mu.Lock()
	u.urlHashes = newURLHashes
	u.domainHashes = newDomainHashes
	u.etag = resp.Header.Get("ETag")
	u.lastLoad = time.Now()
	u.version++
	u.mu.Unlock()

	return true, nil
}

// IsMalicious checks if a URL is in the URLhaus database
func (u *URLhaus) IsMalicious(rawURL string) (bool, *URLhausEntry) {
	normalizedURL := normalizeURLForHash(rawURL)
	urlHash := hashURL(normalizedURL)

	u.mu.RLock()
	defer u.mu.RUnlock()

	if entry, exists := u.urlHashes[urlHash]; exists {
		return true, &entry
	}
	return false, nil
}

// IsDomainMalicious checks if any URL from this domain is in URLhaus
func (u *URLhaus) IsDomainMalicious(domain string) (bool, int) {
	domain = strings.ToLower(domain)

	u.mu.RLock()
	defer u.mu.RUnlock()

	if hashes, exists := u.domainHashes[domain]; exists {
		return true, len(hashes)
	}
	return false, 0
}

// GetEntryCount returns the number of entries in the database
func (u *URLhaus) GetEntryCount() int {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.urlHashes)
}

// GetDomainCount returns the number of unique domains
func (u *URLhaus) GetDomainCount() int {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.domainHashes)
}

// GetLastLoadTime returns when the database was last loaded
func (u *URLhaus) GetLastLoadTime() time.Time {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.lastLoad
}

// GetVersion returns the current version number
func (u *URLhaus) GetVersion() int {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.version
}

// normalizeURLForHash normalizes a URL for consistent hashing
func normalizeURLForHash(rawURL string) string {
	// Lowercase
	url := strings.ToLower(rawURL)

	// Remove trailing slash
	url = strings.TrimSuffix(url, "/")

	// Remove common tracking params would go here
	// but for malware matching we want exact match

	return url
}

// hashURL creates a SHA256 hash of a URL
func hashURL(url string) string {
	hash := sha256.Sum256([]byte(url))
	return hex.EncodeToString(hash[:])
}
