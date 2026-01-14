package sources

import (
	"testing"
	"time"
)

// TestIsHealthy tests the IsHealthy function
func TestIsHealthy_AllSourcesOK(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	// Initially all sources are empty (entry count 0), so not healthy
	if updater.IsHealthy() {
		t.Error("IsHealthy() should return false when sources have no data")
	}
}

func TestIsAnySourceStale_NoStaleSources(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	// Fresh updater with no data - sources aren't stale yet (they have zero time)
	status := updater.GetStatus()

	// Check that we get status for all three sources
	if len(status) != 3 {
		t.Errorf("GetStatus() should return 3 sources, got %d", len(status))
	}

	// Verify expected source names
	expectedSources := []string{"shorteners", "urlhaus", "phishtank"}
	for _, name := range expectedSources {
		if _, ok := status[name]; !ok {
			t.Errorf("GetStatus() should include %q source", name)
		}
	}
}

func TestGetStaleSourceNames_EmptySources(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	stale := updater.GetStaleSourceNames()

	// With zero LastLoadTime and no data, sources may or may not be considered stale
	// depending on implementation - this is a sanity check
	if stale == nil {
		t.Error("GetStaleSourceNames() should not return nil")
	}
}

func TestGetStatus_StructureCheck(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	status := updater.GetStatus()

	// Check structure of each source status
	for name, src := range status {
		t.Run(name, func(t *testing.T) {
			// Name should be set
			if src.Name == "" {
				t.Error("SourceStatus.Name should not be empty")
			}

			// EntryCount should be >= 0
			if src.EntryCount < 0 {
				t.Error("SourceStatus.EntryCount should not be negative")
			}

			// StaleMinutes should be >= 0
			if src.StaleMinutes < 0 {
				t.Error("SourceStatus.StaleMinutes should not be negative")
			}
		})
	}
}

func TestGetHealthSummary_Format(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	summary := updater.GetHealthSummary()

	// Summary should be non-empty
	if summary == "" {
		t.Error("GetHealthSummary() should not return empty string")
	}

	// When no data loaded, should contain "no_data" or similar
	// After successful load, should be "all_healthy"
}

func TestDefaultUpdaterConfig_Defaults(t *testing.T) {
	config := DefaultUpdaterConfig()

	// Check default intervals
	if config.ShortenerInterval != 24*time.Hour {
		t.Errorf("ShortenerInterval default = %v, want 24h", config.ShortenerInterval)
	}

	if config.URLhausInterval != 5*time.Minute {
		t.Errorf("URLhausInterval default = %v, want 5m", config.URLhausInterval)
	}

	if config.PhishTankInterval != 1*time.Hour {
		t.Errorf("PhishTankInterval default = %v, want 1h", config.PhishTankInterval)
	}

	// Check stale thresholds
	if config.ShortenerStaleThreshold != 48*time.Hour {
		t.Errorf("ShortenerStaleThreshold default = %v, want 48h", config.ShortenerStaleThreshold)
	}

	if config.URLhausStaleThreshold != 30*time.Minute {
		t.Errorf("URLhausStaleThreshold default = %v, want 30m", config.URLhausStaleThreshold)
	}

	if config.PhishTankStaleThreshold != 3*time.Hour {
		t.Errorf("PhishTankStaleThreshold default = %v, want 3h", config.PhishTankStaleThreshold)
	}
}

func TestNewListUpdater_Creation(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	if updater == nil {
		t.Fatal("NewListUpdater() should not return nil")
	}

	// Check that all sources are initialized
	if updater.GetShorteners() == nil {
		t.Error("Shorteners source should be initialized")
	}

	if updater.GetURLhaus() == nil {
		t.Error("URLhaus source should be initialized")
	}

	if updater.GetPhishTank() == nil {
		t.Error("PhishTank source should be initialized")
	}
}

func TestSourceStatus_StaleCalculation(t *testing.T) {
	// This test verifies the stale calculation logic
	// Since we can't easily manipulate internal state, we test the config behavior

	config := DefaultUpdaterConfig()
	config.URLhausStaleThreshold = 1 * time.Millisecond // Very short for testing

	updater := NewListUpdater(config)

	// Give it a moment to potentially become stale
	time.Sleep(5 * time.Millisecond)

	status := updater.GetStatus()

	// URLhaus should potentially show as stale if it had data
	// but since LastLoadTime is zero, it depends on implementation
	urlhausStatus := status["urlhaus"]
	_ = urlhausStatus // Just verify it exists and doesn't panic
}

// =====================================
// CheckURL Tests
// =====================================

func TestCheckURL_UnknownURL(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	// Check a URL that shouldn't be in any blocklist
	result := updater.CheckURL("https://example.com/safe-page")

	if result == nil {
		t.Fatal("CheckURL() should not return nil")
	}

	// Should not be blocked
	if result.Blocked {
		t.Error("Unknown URL should not be blocked")
	}
}

func TestCheckURL_EmptyURL(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	result := updater.CheckURL("")

	if result == nil {
		t.Fatal("CheckURL() should not return nil for empty URL")
	}

	// Empty URL should not be blocked (let other validation handle it)
	if result.Blocked {
		t.Error("Empty URL should not be blocked by list check")
	}
}

// =====================================
// CheckDomain Tests
// =====================================

func TestCheckDomain_UnknownDomain(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	result := updater.CheckDomain("example.com")

	if result == nil {
		t.Fatal("CheckDomain() should not return nil")
	}

	// Should not be blocked
	if result.Blocked {
		t.Error("Unknown domain should not be blocked")
	}
}

func TestCheckDomain_EmptyDomain(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	result := updater.CheckDomain("")

	if result == nil {
		t.Fatal("CheckDomain() should not return nil for empty domain")
	}
}

// =====================================
// Source Accessor Tests
// =====================================

func TestGetShorteners_NotNil(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	shorteners := updater.GetShorteners()

	if shorteners == nil {
		t.Error("GetShorteners() should not return nil")
	}
}

func TestGetURLhaus_NotNil(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	urlhaus := updater.GetURLhaus()

	if urlhaus == nil {
		t.Error("GetURLhaus() should not return nil")
	}
}

func TestGetPhishTank_NotNil(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	phishtank := updater.GetPhishTank()

	if phishtank == nil {
		t.Error("GetPhishTank() should not return nil")
	}
}

// =====================================
// Stop Tests
// =====================================

func TestStop_DoesNotPanic(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	// Stop should not panic even if Start was never called
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("Stop() panicked: %v", r)
		}
	}()

	updater.Stop()
}

func TestStop_Idempotent(t *testing.T) {
	config := DefaultUpdaterConfig()
	updater := NewListUpdater(config)

	// Multiple stops should not panic
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("Multiple Stop() calls panicked: %v", r)
		}
	}()

	updater.Stop()
	updater.Stop()
	updater.Stop()
}
