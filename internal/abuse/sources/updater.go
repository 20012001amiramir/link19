package sources

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// ListUpdater manages background updates for all abuse lists
type ListUpdater struct {
	shorteners *ShortenerBlocklist
	urlhaus    *URLhaus
	phishtank  *PhishTank

	// Update intervals
	shortenerInterval time.Duration
	urlhausInterval   time.Duration
	phishtankInterval time.Duration

	// Stale thresholds
	shortenerStaleThreshold time.Duration
	urlhausStaleThreshold   time.Duration
	phishtankStaleThreshold time.Duration

	// State tracking
	mu            sync.RWMutex
	lastErrors    map[string]error
	lastUpdates   map[string]time.Time
	retryBackoffs map[string]time.Duration

	// Lifecycle
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// Callbacks for notifications
	onUpdate func(source string, updated bool, err error)
}

// UpdaterConfig holds configuration for the list updater
type UpdaterConfig struct {
	ShortenerInterval time.Duration
	URLhausInterval   time.Duration
	PhishTankInterval time.Duration
	PhishTankAPIKey   string
	OnUpdate          func(source string, updated bool, err error)

	// Stale thresholds - how long before data is considered stale
	ShortenerStaleThreshold time.Duration
	URLhausStaleThreshold   time.Duration
	PhishTankStaleThreshold time.Duration
}

// DefaultUpdaterConfig returns sensible defaults
func DefaultUpdaterConfig() UpdaterConfig {
	return UpdaterConfig{
		ShortenerInterval: 24 * time.Hour,  // Daily
		URLhausInterval:   5 * time.Minute, // URLhaus updates every 5 min
		PhishTankInterval: 1 * time.Hour,   // Hourly
		OnUpdate:          nil,

		// Stale thresholds (2x normal interval is reasonable)
		ShortenerStaleThreshold: 48 * time.Hour,  // 2 days
		URLhausStaleThreshold:   30 * time.Minute, // 30 min
		PhishTankStaleThreshold: 3 * time.Hour,   // 3 hours
	}
}

// NewListUpdater creates a new list updater with all sources
func NewListUpdater(config UpdaterConfig) *ListUpdater {
	ctx, cancel := context.WithCancel(context.Background())

	return &ListUpdater{
		shorteners:              NewShortenerBlocklist(),
		urlhaus:                 NewURLhaus(),
		phishtank:               NewPhishTank(config.PhishTankAPIKey),
		shortenerInterval:       config.ShortenerInterval,
		urlhausInterval:         config.URLhausInterval,
		phishtankInterval:       config.PhishTankInterval,
		shortenerStaleThreshold: config.ShortenerStaleThreshold,
		urlhausStaleThreshold:   config.URLhausStaleThreshold,
		phishtankStaleThreshold: config.PhishTankStaleThreshold,
		lastErrors:              make(map[string]error),
		lastUpdates:             make(map[string]time.Time),
		retryBackoffs:           make(map[string]time.Duration),
		ctx:                     ctx,
		cancel:                  cancel,
		onUpdate:                config.OnUpdate,
	}
}

// Start begins background updates for all sources
// This performs an initial load then starts periodic updates
func (u *ListUpdater) Start() error {
	// Initial load (blocking)
	log.Println("[ListUpdater] Performing initial load of all sources...")

	ctx, cancel := context.WithTimeout(u.ctx, 2*time.Minute)
	defer cancel()

	// Load all sources concurrently for initial load
	var wg sync.WaitGroup
	errors := make(chan error, 3)

	wg.Add(3)

	go func() {
		defer wg.Done()
		if _, err := u.shorteners.LoadFromRemote(ctx); err != nil {
			log.Printf("[ListUpdater] Warning: shorteners initial load failed: %v", err)
			errors <- err
		} else {
			log.Printf("[ListUpdater] Shorteners loaded: %d domains", u.shorteners.GetDomainCount())
		}
	}()

	go func() {
		defer wg.Done()
		if _, err := u.urlhaus.LoadFromRemote(ctx); err != nil {
			log.Printf("[ListUpdater] Warning: URLhaus initial load failed: %v", err)
			errors <- err
		} else {
			log.Printf("[ListUpdater] URLhaus loaded: %d URLs, %d domains",
				u.urlhaus.GetEntryCount(), u.urlhaus.GetDomainCount())
		}
	}()

	go func() {
		defer wg.Done()
		if _, err := u.phishtank.LoadFromRemote(ctx); err != nil {
			log.Printf("[ListUpdater] Warning: PhishTank initial load failed: %v", err)
			errors <- err
		} else {
			log.Printf("[ListUpdater] PhishTank loaded: %d URLs, %d domains",
				u.phishtank.GetEntryCount(), u.phishtank.GetDomainCount())
		}
	}()

	wg.Wait()
	close(errors)

	// Count errors
	errCount := 0
	for range errors {
		errCount++
	}

	if errCount == 3 {
		log.Println("[ListUpdater] WARNING: All initial loads failed, using embedded defaults only")
	}

	// Start background update goroutines
	u.startUpdater("shorteners", u.shortenerInterval, func(ctx context.Context) (bool, error) {
		return u.shorteners.LoadFromRemote(ctx)
	})

	u.startUpdater("urlhaus", u.urlhausInterval, func(ctx context.Context) (bool, error) {
		return u.urlhaus.LoadFromRemote(ctx)
	})

	u.startUpdater("phishtank", u.phishtankInterval, func(ctx context.Context) (bool, error) {
		return u.phishtank.LoadFromRemote(ctx)
	})

	log.Println("[ListUpdater] Background update goroutines started")
	return nil
}

// startUpdater starts a background goroutine for a single source
func (u *ListUpdater) startUpdater(name string, interval time.Duration, loadFunc func(context.Context) (bool, error)) {
	u.wg.Add(1)
	go func() {
		defer u.wg.Done()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-u.ctx.Done():
				log.Printf("[ListUpdater] Stopping %s updater", name)
				return
			case <-ticker.C:
				u.updateSource(name, loadFunc)
			}
		}
	}()
}

// updateSource performs a single update with retry logic
func (u *ListUpdater) updateSource(name string, loadFunc func(context.Context) (bool, error)) {
	ctx, cancel := context.WithTimeout(u.ctx, 60*time.Second)
	defer cancel()

	updated, err := loadFunc(ctx)

	u.mu.Lock()
	defer u.mu.Unlock()

	if err != nil {
		u.lastErrors[name] = err

		// Calculate backoff
		backoff := u.retryBackoffs[name]
		if backoff == 0 {
			backoff = 1 * time.Minute
		} else {
			backoff *= 2
			if backoff > 1*time.Hour {
				backoff = 1 * time.Hour
			}
		}
		u.retryBackoffs[name] = backoff

		log.Printf("[ListUpdater] %s update failed (retry in %v): %v", name, backoff, err)

		// Schedule retry
		go func() {
			select {
			case <-u.ctx.Done():
				return
			case <-time.After(backoff):
				u.updateSource(name, loadFunc)
			}
		}()
	} else {
		// Success - reset backoff
		u.lastErrors[name] = nil
		u.retryBackoffs[name] = 0
		if updated {
			u.lastUpdates[name] = time.Now()
			log.Printf("[ListUpdater] %s updated successfully", name)
		}
	}

	// Notify callback
	if u.onUpdate != nil {
		u.onUpdate(name, updated, err)
	}
}

// Stop gracefully stops all background updates
func (u *ListUpdater) Stop() {
	log.Println("[ListUpdater] Stopping...")
	u.cancel()
	u.wg.Wait()
	log.Println("[ListUpdater] Stopped")
}

// GetShorteners returns the shortener blocklist
func (u *ListUpdater) GetShorteners() *ShortenerBlocklist {
	return u.shorteners
}

// GetURLhaus returns the URLhaus database
func (u *ListUpdater) GetURLhaus() *URLhaus {
	return u.urlhaus
}

// GetPhishTank returns the PhishTank database
func (u *ListUpdater) GetPhishTank() *PhishTank {
	return u.phishtank
}

// ForceUpdate triggers an immediate update of all sources
func (u *ListUpdater) ForceUpdate() error {
	log.Println("[ListUpdater] Force update triggered")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	var lastErr error
	var updated int

	// Update shorteners
	if changed, err := u.shorteners.LoadFromRemote(ctx); err != nil {
		log.Printf("[ListUpdater] Force update shorteners failed: %v", err)
		lastErr = err
	} else if changed {
		updated++
		log.Printf("[ListUpdater] Force update shorteners: updated")
	}

	// Update URLhaus
	if changed, err := u.urlhaus.LoadFromRemote(ctx); err != nil {
		log.Printf("[ListUpdater] Force update URLhaus failed: %v", err)
		lastErr = err
	} else if changed {
		updated++
		log.Printf("[ListUpdater] Force update URLhaus: updated")
	}

	// Update PhishTank
	if changed, err := u.phishtank.LoadFromRemote(ctx); err != nil {
		log.Printf("[ListUpdater] Force update PhishTank failed: %v", err)
		lastErr = err
	} else if changed {
		updated++
		log.Printf("[ListUpdater] Force update PhishTank: updated")
	}

	log.Printf("[ListUpdater] Force update completed: %d sources updated", updated)
	return lastErr
}

// GetStatus returns the current status of all sources
func (u *ListUpdater) GetStatus() map[string]SourceStatus {
	u.mu.RLock()
	defer u.mu.RUnlock()

	now := time.Now()

	// Calculate stale status for shorteners
	shortenerLastUpdate := u.shorteners.GetLastLoadTime()
	shortenerStale := false
	shortenerStaleMinutes := 0
	if !shortenerLastUpdate.IsZero() && u.shortenerStaleThreshold > 0 {
		staleDuration := now.Sub(shortenerLastUpdate) - u.shortenerStaleThreshold
		if staleDuration > 0 {
			shortenerStale = true
			shortenerStaleMinutes = int(staleDuration.Minutes())
		}
	}

	// Calculate stale status for urlhaus
	urlhausLastUpdate := u.urlhaus.GetLastLoadTime()
	urlhausStale := false
	urlhausStaleMinutes := 0
	if !urlhausLastUpdate.IsZero() && u.urlhausStaleThreshold > 0 {
		staleDuration := now.Sub(urlhausLastUpdate) - u.urlhausStaleThreshold
		if staleDuration > 0 {
			urlhausStale = true
			urlhausStaleMinutes = int(staleDuration.Minutes())
		}
	}

	// Calculate stale status for phishtank
	phishtankLastUpdate := u.phishtank.GetLastLoadTime()
	phishtankStale := false
	phishtankStaleMinutes := 0
	if !phishtankLastUpdate.IsZero() && u.phishtankStaleThreshold > 0 {
		staleDuration := now.Sub(phishtankLastUpdate) - u.phishtankStaleThreshold
		if staleDuration > 0 {
			phishtankStale = true
			phishtankStaleMinutes = int(staleDuration.Minutes())
		}
	}

	return map[string]SourceStatus{
		"shorteners": {
			Name:         "Shortener Blocklist",
			LastUpdate:   shortenerLastUpdate,
			EntryCount:   u.shorteners.GetDomainCount(),
			LastError:    u.lastErrors["shorteners"],
			Healthy:      u.shorteners.GetDomainCount() > 0,
			Stale:        shortenerStale,
			StaleMinutes: shortenerStaleMinutes,
		},
		"urlhaus": {
			Name:         "URLhaus (abuse.ch)",
			LastUpdate:   urlhausLastUpdate,
			EntryCount:   u.urlhaus.GetEntryCount(),
			LastError:    u.lastErrors["urlhaus"],
			Version:      u.urlhaus.GetVersion(),
			Healthy:      u.urlhaus.GetEntryCount() > 0,
			Stale:        urlhausStale,
			StaleMinutes: urlhausStaleMinutes,
		},
		"phishtank": {
			Name:         "PhishTank",
			LastUpdate:   phishtankLastUpdate,
			EntryCount:   u.phishtank.GetEntryCount(),
			LastError:    u.lastErrors["phishtank"],
			Version:      u.phishtank.GetVersion(),
			Healthy:      u.phishtank.GetEntryCount() > 0,
			Stale:        phishtankStale,
			StaleMinutes: phishtankStaleMinutes,
		},
	}
}

// SourceStatus represents the status of a single source
type SourceStatus struct {
	Name         string
	LastUpdate   time.Time
	EntryCount   int
	Version      int
	LastError    error
	Healthy      bool
	Stale        bool          // Data is older than stale threshold
	StaleMinutes int           // How many minutes past stale threshold
}

// IsHealthy returns true if all sources have data and are not stale
func (u *ListUpdater) IsHealthy() bool {
	status := u.GetStatus()
	for _, src := range status {
		if !src.Healthy || src.Stale {
			return false
		}
	}
	return true
}

// IsAnySourceStale returns true if any source data is stale
func (u *ListUpdater) IsAnySourceStale() bool {
	status := u.GetStatus()
	for _, src := range status {
		if src.Stale {
			return true
		}
	}
	return false
}

// GetStaleSourceNames returns the names of stale sources
func (u *ListUpdater) GetStaleSourceNames() []string {
	var stale []string
	status := u.GetStatus()
	for name, src := range status {
		if src.Stale {
			stale = append(stale, name)
		}
	}
	return stale
}

// GetHealthSummary returns a summary of source health for logging
func (u *ListUpdater) GetHealthSummary() string {
	status := u.GetStatus()
	var issues []string
	for name, src := range status {
		if !src.Healthy {
			issues = append(issues, name+":no_data")
		} else if src.Stale {
			issues = append(issues, fmt.Sprintf("%s:stale_%dm", name, src.StaleMinutes))
		}
	}
	if len(issues) == 0 {
		return "all_healthy"
	}
	return "issues:" + strings.Join(issues, ",")
}

// CheckURL checks a URL against all sources
// Returns the first match found with source information
func (u *ListUpdater) CheckURL(rawURL string) *CheckResult {
	// Check URLhaus (malware)
	if isMalicious, entry := u.urlhaus.IsMalicious(rawURL); isMalicious {
		return &CheckResult{
			Blocked:    true,
			Source:     "urlhaus",
			Reason:     "malware",
			Threat:     entry.Threat,
			Confidence: 1.0,
		}
	}

	// Check PhishTank (phishing)
	if isPhishing, entry := u.phishtank.IsPhishing(rawURL); isPhishing {
		return &CheckResult{
			Blocked:    true,
			Source:     "phishtank",
			Reason:     "phishing",
			Target:     entry.Target,
			Confidence: 1.0,
		}
	}

	// Check if it's a shortener
	if u.shorteners.IsShortenerURL(rawURL) {
		return &CheckResult{
			Blocked:    true,
			Source:     "shorteners",
			Reason:     "nested_shortener",
			Confidence: 1.0,
		}
	}

	return &CheckResult{
		Blocked: false,
	}
}

// CheckDomain checks a domain against all sources
// Returns aggregated risk information
func (u *ListUpdater) CheckDomain(domain string) *DomainCheckResult {
	result := &DomainCheckResult{
		Domain:  domain,
		Blocked: false,
	}

	// Check if it's a shortener domain
	if u.shorteners.IsShortener(domain) {
		result.Blocked = true
		result.Reason = "shortener_domain"
		return result
	}

	// Check URLhaus domain
	if hasMalware, count := u.urlhaus.IsDomainMalicious(domain); hasMalware {
		result.MalwareURLs = count
		result.RiskScore += float64(count) * 25 // 25 points per malware URL
	}

	// Check PhishTank domain
	if hasPhishing, count, target := u.phishtank.IsDomainPhishing(domain); hasPhishing {
		result.PhishingURLs = count
		result.TargetedBrand = target
		result.RiskScore += float64(count) * 30 // 30 points per phishing URL
	}

	// Block if risk score is too high
	if result.RiskScore >= 50 {
		result.Blocked = true
		result.Reason = "high_risk_domain"
	}

	return result
}

// CheckResult represents the result of checking a URL
type CheckResult struct {
	Blocked    bool
	Source     string
	Reason     string
	Threat     string  // For malware
	Target     string  // For phishing (brand being impersonated)
	Confidence float64 // 0.0 to 1.0
}

// DomainCheckResult represents the result of checking a domain
type DomainCheckResult struct {
	Domain        string
	Blocked       bool
	Reason        string
	RiskScore     float64
	MalwareURLs   int
	PhishingURLs  int
	TargetedBrand string
}
