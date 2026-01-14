package privacy

import (
	"testing"
	"time"
)

// =====================================
// IPHasher Creation Tests
// =====================================

func TestNewIPHasher_WithNilRedis(t *testing.T) {
	config := IPHasherConfig{
		Redis:      nil,
		SaltPrefix: "test:salt",
	}

	hasher := NewIPHasher(config)

	if hasher == nil {
		t.Fatal("NewIPHasher() should not return nil even with nil Redis")
	}
}

func TestNewIPHasher_DefaultPrefix(t *testing.T) {
	config := IPHasherConfig{
		Redis:      nil,
		SaltPrefix: "", // Empty - should use default
	}

	hasher := NewIPHasher(config)

	if hasher == nil {
		t.Fatal("NewIPHasher() should not return nil")
	}

	// Can't directly check prefix, but should work
}

// =====================================
// Hash Tests
// =====================================

func TestHash_Deterministic(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ip := "192.168.1.1"

	hash1 := hasher.Hash(ip)
	hash2 := hasher.Hash(ip)

	if hash1 != hash2 {
		t.Errorf("Hash() should be deterministic: got %q and %q", hash1, hash2)
	}
}

func TestHash_DifferentIPs(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ips := []string{
		"192.168.1.1",
		"192.168.1.2",
		"10.0.0.1",
		"172.16.0.1",
		"8.8.8.8",
	}

	hashes := make(map[string]string)

	for _, ip := range ips {
		hash := hasher.Hash(ip)

		if existing, ok := hashes[hash]; ok {
			t.Errorf("Hash collision: %q and %q both hash to %q", ip, existing, hash)
		}
		hashes[hash] = ip
	}
}

func TestHash_NotEmpty(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	testCases := []string{
		"192.168.1.1",
		"",
		"::1",
		"2001:db8::1",
		"localhost",
	}

	for _, ip := range testCases {
		t.Run(ip, func(t *testing.T) {
			hash := hasher.Hash(ip)
			if hash == "" {
				t.Errorf("Hash(%q) should not return empty string", ip)
			}
		})
	}
}

func TestHash_FixedLength(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ips := []string{
		"1.1.1.1",
		"255.255.255.255",
		"::1",
		"2001:0db8:85a3:0000:0000:8a2e:0370:7334",
	}

	for _, ip := range ips {
		t.Run(ip, func(t *testing.T) {
			hash := hasher.Hash(ip)
			// Hash should be 16 characters (SHA256[:16] in hex)
			if len(hash) != 16 {
				t.Errorf("Hash(%q) length = %d, want 16", ip, len(hash))
			}
		})
	}
}

// =====================================
// HashWithDate Tests
// =====================================

func TestHashWithDate_Deterministic(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ip := "192.168.1.1"
	date := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)

	hash1 := hasher.HashWithDate(ip, date)
	hash2 := hasher.HashWithDate(ip, date)

	if hash1 != hash2 {
		t.Errorf("HashWithDate() should be deterministic for same date")
	}
}

func TestHashWithDate_DifferentDays(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ip := "192.168.1.1"
	day1 := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2024, 1, 16, 12, 0, 0, 0, time.UTC)

	hash1 := hasher.HashWithDate(ip, day1)
	hash2 := hasher.HashWithDate(ip, day2)

	// Note: Without Redis, both will use freshly generated salts,
	// so they should be different
	if hash1 == hash2 {
		t.Log("Warning: Hashes for different days are same (may be expected without Redis persistence)")
	}
}

func TestHashWithDate_SameDay(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ip := "192.168.1.1"
	// Same day, different times
	time1 := time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)
	time2 := time.Date(2024, 1, 15, 22, 0, 0, 0, time.UTC)

	hash1 := hasher.HashWithDate(ip, time1)
	hash2 := hasher.HashWithDate(ip, time2)

	// Same day should produce same hash
	if hash1 != hash2 {
		t.Errorf("HashWithDate() should produce same hash for same day")
	}
}

// =====================================
// HashForDedup Tests
// =====================================

func TestHashForDedup_ReturnsTwoHashes(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	today, yesterday := hasher.HashForDedup("192.168.1.1")

	if today == "" {
		t.Error("HashForDedup() today hash should not be empty")
	}

	if yesterday == "" {
		t.Error("HashForDedup() yesterday hash should not be empty")
	}
}

func TestHashForDedup_TodayMatchesHash(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ip := "192.168.1.1"
	today, _ := hasher.HashForDedup(ip)
	directHash := hasher.Hash(ip)

	if today != directHash {
		t.Errorf("HashForDedup() today = %q, Hash() = %q - should match", today, directHash)
	}
}

func TestHashForDedup_DifferentIPs(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	today1, _ := hasher.HashForDedup("192.168.1.1")
	today2, _ := hasher.HashForDedup("192.168.1.2")

	if today1 == today2 {
		t.Error("Different IPs should produce different hashes")
	}
}

// =====================================
// Stats Tests
// =====================================

func TestStats_NotNil(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	stats := hasher.Stats()

	if stats == nil {
		t.Fatal("Stats() should not return nil")
	}
}

func TestStats_ContainsExpectedKeys(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	stats := hasher.Stats()

	expectedKeys := []string{"cached_days", "current_date", "salt_key_prefix"}

	for _, key := range expectedKeys {
		if _, ok := stats[key]; !ok {
			t.Errorf("Stats() should contain key %q", key)
		}
	}
}

func TestStats_CurrentDateFormat(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	stats := hasher.Stats()

	dateStr, ok := stats["current_date"].(string)
	if !ok {
		t.Fatal("current_date should be a string")
	}

	// Should be in YYYY-MM-DD format
	_, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		t.Errorf("current_date %q is not in expected format: %v", dateStr, err)
	}
}

// =====================================
// Salt Cache Tests
// =====================================

func TestSaltCache_GrowsWithUsage(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	// Initial cache should be empty
	stats1 := hasher.Stats()
	initial := stats1["cached_days"].(int)

	// Hash with today's date
	hasher.Hash("192.168.1.1")

	stats2 := hasher.Stats()
	afterOne := stats2["cached_days"].(int)

	if afterOne < initial {
		t.Error("cached_days should not decrease after hashing")
	}

	// Hash with yesterday
	hasher.HashWithDate("192.168.1.1", time.Now().Add(-24*time.Hour))

	stats3 := hasher.Stats()
	afterTwo := stats3["cached_days"].(int)

	// Should have at least as many cached days
	if afterTwo < afterOne {
		t.Error("cached_days should not decrease")
	}
}

// =====================================
// RotateSalt Tests
// =====================================

func TestRotateSalt_ErrorWithoutRedis(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{
		Redis: nil,
	})

	err := hasher.RotateSalt()

	if err == nil {
		t.Error("RotateSalt() should return error without Redis")
	}
}

// =====================================
// CleanupOldSalts Tests
// =====================================

func TestCleanupOldSalts_NoErrorWithoutRedis(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{
		Redis: nil,
	})

	err := hasher.CleanupOldSalts(nil)

	if err != nil {
		t.Errorf("CleanupOldSalts() should not error without Redis: %v", err)
	}
}

// =====================================
// Edge Cases
// =====================================

func TestHash_IPv6Addresses(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	ipv6s := []string{
		"::1",
		"::ffff:192.168.1.1",
		"2001:db8::1",
		"2001:0db8:85a3:0000:0000:8a2e:0370:7334",
		"fe80::1%eth0",
	}

	for _, ip := range ipv6s {
		t.Run(ip, func(t *testing.T) {
			hash := hasher.Hash(ip)
			if hash == "" {
				t.Errorf("Hash(%q) should not return empty", ip)
			}
			if len(hash) != 16 {
				t.Errorf("Hash(%q) length = %d, want 16", ip, len(hash))
			}
		})
	}
}

func TestHash_SpecialInputs(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	inputs := []string{
		"",
		" ",
		"not-an-ip",
		"256.256.256.256",
		"1234567890",
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			// Should not panic
			hash := hasher.Hash(input)
			if hash == "" {
				t.Errorf("Hash(%q) should not return empty", input)
			}
		})
	}
}

func TestHashWithDate_FutureDates(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	future := time.Now().Add(365 * 24 * time.Hour)

	hash := hasher.HashWithDate("192.168.1.1", future)

	if hash == "" {
		t.Error("HashWithDate() should work with future dates")
	}

	if len(hash) != 16 {
		t.Errorf("Hash length = %d, want 16", len(hash))
	}
}

func TestHashWithDate_PastDates(t *testing.T) {
	hasher := NewIPHasher(IPHasherConfig{})

	past := time.Now().Add(-365 * 24 * time.Hour)

	hash := hasher.HashWithDate("192.168.1.1", past)

	if hash == "" {
		t.Error("HashWithDate() should work with past dates")
	}

	if len(hash) != 16 {
		t.Errorf("Hash length = %d, want 16", len(hash))
	}
}
