package shortener

import (
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	v := NewValidator()

	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		// Valid URLs
		{"valid https", "https://example.com", false},
		{"valid http", "http://example.com", false},
		{"valid with path", "https://example.com/path/to/page", false},
		{"valid with query", "https://example.com?foo=bar", false},
		{"valid with port", "https://example.com:8080/path", false},
		{"valid subdomain", "https://sub.example.com", false},

		// Invalid - duplicate protocol
		{"duplicate https", "https://https://example.com", true},
		{"duplicate http", "http://http://example.com", true},
		{"mixed protocols", "https://http://example.com", true},
		{"duplicate with space", "https:// https://example.com", true},

		// Invalid - multiple protocols
		{"protocol in path", "https://example.com/redirect?url=https://evil.com", true},

		// Invalid - malformed
		{"missing slashes", "https:example.com", true},
		{"single slash", "https:/example.com", true},
		{"typo htp", "htp://example.com", true},
		{"typo htps", "htps://example.com", true},

		// Invalid - bad host
		{"double dot in host", "https://example..com", true},
		{"no domain", "https://localhost", true},
		{"empty host", "https://", true},

		// Edge cases
		{"empty string", "", true},
		{"only spaces", "   ", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.ValidateURL(tt.url)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateURL(%q) error = %v, wantErr %v", tt.url, err, tt.wantErr)
			}
		})
	}
}

func TestNormalizeURL(t *testing.T) {
	v := NewValidator()

	tests := []struct {
		name    string
		url     string
		want    string
		wantErr bool
	}{
		// Valid - should normalize
		{"add https", "example.com", "https://example.com", false},
		{"keep https", "https://example.com", "https://example.com", false},
		{"keep http", "http://example.com", "http://example.com", false},
		{"lowercase host", "https://EXAMPLE.COM", "https://example.com", false},
		{"trim spaces", "  https://example.com  ", "https://example.com", false},

		// Invalid - should error
		{"duplicate protocol", "https://https://example.com", "", true},
		{"protocol inside", "example.com/https://evil.com", "", true},
		{"bad host", "https://example..com", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := v.NormalizeURL(tt.url)
			if (err != nil) != tt.wantErr {
				t.Errorf("NormalizeURL(%q) error = %v, wantErr %v", tt.url, err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("NormalizeURL(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

// =====================================
// Reserved Aliases Tests
// =====================================

func TestIsValidCustomShortCode_ReservedSystemRoutes(t *testing.T) {
	v := NewValidator()

	// System routes that should be blocked
	systemRoutes := []string{
		"api", "admin", "login", "logout", "register", "auth", "oauth",
		"webhook", "webhooks", "callback", "health", "healthz", "ping",
		"status", "metrics", "stats", "static", "assets", "docs",
		"settings", "dashboard", "panel", "console", "favicon", "robots",
	}

	for _, code := range systemRoutes {
		t.Run(code, func(t *testing.T) {
			err := v.IsValidCustomShortCode(code)
			if err == nil {
				t.Errorf("IsValidCustomShortCode(%q) should return error for system route", code)
			}
			// Also test uppercase
			err = v.IsValidCustomShortCode(strings.ToUpper(code))
			if err == nil {
				t.Errorf("IsValidCustomShortCode(%q) should return error for uppercase system route", strings.ToUpper(code))
			}
		})
	}
}

func TestIsValidCustomShortCode_ReservedBrands(t *testing.T) {
	v := NewValidator()

	// Brand names that should be blocked
	brands := []string{
		"google", "paypal", "telegram", "apple", "microsoft", "amazon",
		"facebook", "instagram", "twitter", "youtube", "whatsapp",
		"sberbank", "tinkoff", "yandex", "vk", "ozon", "wildberries",
		"coinbase", "binance", "metamask", "stripe", "visa", "mastercard",
	}

	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			err := v.IsValidCustomShortCode(brand)
			if err == nil {
				t.Errorf("IsValidCustomShortCode(%q) should return error for brand", brand)
			}
		})
	}
}

func TestIsValidCustomShortCode_DangerousWords(t *testing.T) {
	v := NewValidator()

	// Dangerous words often used in phishing
	dangerous := []string{
		"password", "verify", "verification", "confirm", "confirmation",
		"account", "security", "secure", "bank", "banking", "wallet",
		"payment", "update", "upgrade", "reset", "recovery",
		"urgent", "suspended", "locked", "limited", "expire", "expired",
		"bonus", "gift", "prize", "winner", "free", "promo",
	}

	for _, word := range dangerous {
		t.Run(word, func(t *testing.T) {
			err := v.IsValidCustomShortCode(word)
			if err == nil {
				t.Errorf("IsValidCustomShortCode(%q) should return error for dangerous word", word)
			}
		})
	}
}

// =====================================
// Homoglyph Detection Tests
// =====================================

func TestIsValidCustomShortCode_Homoglyphs_Numbers(t *testing.T) {
	v := NewValidator()

	// Number substitutions that map to brand names
	tests := []struct {
		name    string
		code    string
		brand   string
		wantErr bool
	}{
		{"g00gle with zeros", "g00gle", "google", true},
		{"g0ogle single zero", "g0ogle", "google", true},
		{"goog1e with one", "goog1e", "google", true},
		{"pay0al", "pay0al", "paypal", false}, // doesn't normalize to paypal
		{"p4yp4l with fours", "p4yp4l", "paypal", true},
		{"s8erbank with 8", "s8erbank", "sberbank", true},
		{"t1nkoff with 1", "t1nkoff", "tinkoff", true},
		{"y4ndex with 4", "y4ndex", "yandex", true},
		{"m1crosoft", "m1crosoft", "microsoft", true},
		{"4m4z0n", "4m4z0n", "amazon", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v (maps to %s)",
					tt.code, err, tt.wantErr, tt.brand)
			}
		})
	}
}

func TestIsValidCustomShortCode_Homoglyphs_Cyrillic(t *testing.T) {
	v := NewValidator()

	// Cyrillic characters that look like Latin
	tests := []struct {
		name    string
		code    string
		wantErr bool
		reason  string
	}{
		{"pаypal cyrillic а", "pаypal", true, "Cyrillic а looks like Latin a"},
		{"gооgle cyrillic о", "gооgle", true, "Cyrillic о looks like Latin o"},
		{"googlе cyrillic е", "googlе", true, "Cyrillic е looks like Latin e"},
		{"miсrosoft cyrillic с", "miсrosoft", true, "Cyrillic с looks like Latin c"},
		{"уandex cyrillic у", "уandex", true, "Cyrillic у looks like Latin y"},
		{"teleграм partial cyrillic", "teleграм", true, "Mixed scripts"},
		{"vkontаkte cyrillic а", "vkontаkte", true, "Cyrillic а in brand"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v (%s)",
					tt.code, err, tt.wantErr, tt.reason)
			}
		})
	}
}

func TestIsValidCustomShortCode_Homoglyphs_Combined(t *testing.T) {
	v := NewValidator()

	// Combination of number and cyrillic substitutions
	tests := []struct {
		name    string
		code    string
		wantErr bool
	}{
		{"g00glе zeros and cyrillic е", "g00glе", true},
		{"pаyp4l cyrillic а and 4", "pаyp4l", true},
		{"s8еrbank 8 and cyrillic е", "s8еrbank", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v",
					tt.code, err, tt.wantErr)
			}
		})
	}
}

// =====================================
// Mixed Scripts Tests
// =====================================

func TestIsValidCustomShortCode_MixedScripts(t *testing.T) {
	v := NewValidator()

	tests := []struct {
		name    string
		code    string
		wantErr bool
		reason  string
	}{
		{"pure latin", "helloworld", false, "Only Latin characters"},
		{"latin with numbers", "hello123", false, "Numbers are allowed"},
		{"latin with dash", "hello-world", false, "Dashes are allowed"},
		{"latin with underscore", "hello_world", false, "Underscores are allowed"},
		{"pure cyrillic", "привет", true, "Cyrillic only - not allowed by ASCII rule"},
		{"mixed latin cyrillic", "hеllo", true, "Latin h + Cyrillic е + Latin llo"},
		{"mixed cyrillic latin", "приvет", true, "Cyrillic + Latin v + Cyrillic"},
		{"greek letter", "αtest", true, "Greek alpha mixed with Latin"},
		{"latin lookalike cyrillic", "tеst", true, "Latin t + Cyrillic е + Latin st"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v (%s)",
					tt.code, err, tt.wantErr, tt.reason)
			}
		})
	}
}

// =====================================
// Brand Impersonation Tests
// =====================================

func TestIsValidCustomShortCode_BrandImpersonation(t *testing.T) {
	v := NewValidator()

	// Brand name as substring (common phishing pattern)
	tests := []struct {
		name    string
		code    string
		wantErr bool
	}{
		{"google-support", "google-support", true},
		{"paypal-verify", "paypal-verify", true},
		{"telegram-update", "telegram-update", true},
		{"sberbank-security", "sberbank-security", true},
		{"amazon-order", "amazon-order", true},
		{"apple-id", "apple-id", true},
		{"microsoft-account", "microsoft-account", true},

		// These should NOT be blocked (brand not present)
		{"mylink123", "mylink123", false},
		{"test-page", "test-page", false},
		{"user-profile", "user-profile", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v",
					tt.code, err, tt.wantErr)
			}
		})
	}
}

// =====================================
// Valid Short Codes Tests
// =====================================

func TestIsValidCustomShortCode_ValidCodes(t *testing.T) {
	v := NewValidator()

	// These should all be valid
	validCodes := []string{
		"mylink",
		"test123",
		"user-page",
		"my_link",
		"abc",           // min length 3
		"abcdefghijklmnopqrst", // max length 20
		"a1b2c3",
		"link-2024",
	}

	for _, code := range validCodes {
		t.Run(code, func(t *testing.T) {
			err := v.IsValidCustomShortCode(code)
			if err != nil {
				t.Errorf("IsValidCustomShortCode(%q) unexpected error: %v", code, err)
			}
		})
	}
}

func TestIsValidCustomShortCode_InvalidLength(t *testing.T) {
	v := NewValidator()

	tests := []struct {
		name    string
		code    string
		wantErr bool
	}{
		{"too short - 2 chars", "ab", true},
		{"min length - 3 chars", "abc", false},
		{"max length - 20 chars", "abcdefghijklmnopqrst", false},
		{"too long - 21 chars", "abcdefghijklmnopqrstu", true},
		{"empty", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.IsValidCustomShortCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("IsValidCustomShortCode(%q) error = %v, wantErr %v",
					tt.code, err, tt.wantErr)
			}
		})
	}
}

func TestIsValidCustomShortCode_InvalidCharacters(t *testing.T) {
	v := NewValidator()

	// Characters that should not be allowed
	invalidCodes := []string{
		"test@link",    // @
		"test.link",    // .
		"test link",    // space
		"test/link",    // /
		"test?link",    // ?
		"test#link",    // #
		"test&link",    // &
		"test=link",    // =
		"test+link",    // +
		"test%link",    // %
	}

	for _, code := range invalidCodes {
		t.Run(code, func(t *testing.T) {
			err := v.IsValidCustomShortCode(code)
			if err == nil {
				t.Errorf("IsValidCustomShortCode(%q) should return error for invalid characters", code)
			}
		})
	}
}

// =====================================
// Normalize Alias Helper Tests
// =====================================

func TestNormalizeAlias(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"lowercase", "HELLO", "hello"},
		{"zero to o", "g00gle", "google"},
		{"one to l", "he11o", "hello"},
		{"four to a", "p4yp4l", "paypal"},
		{"five to s", "te5t", "test"},
		{"eight to b", "s8er", "sber"},
		{"cyrillic a", "pаypal", "paypal"}, // Cyrillic а
		{"cyrillic e", "googlе", "google"}, // Cyrillic е
		{"cyrillic o", "gооgle", "google"}, // Cyrillic о
		{"combined", "g00glе", "google"},   // Multiple substitutions
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeAlias(tt.input)
			if got != tt.want {
				t.Errorf("normalizeAlias(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestHasMixedScripts(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"pure latin", "hello", false},
		{"latin with numbers", "hello123", false},
		{"latin with dash", "hello-world", false},
		{"cyrillic only", "привет", false},
		{"mixed latin cyrillic", "hеllo", true},    // Cyrillic е
		{"mixed cyrillic latin", "приvет", true},   // Latin v
		{"greek mixed", "αtest", true},              // Greek alpha
		{"all numbers dashes", "123-456", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hasMixedScripts(tt.input)
			if got != tt.want {
				t.Errorf("hasMixedScripts(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestIsBrandImpersonation(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"exact google", "google", true},
		{"exact paypal", "paypal", true},
		{"google prefix", "google-support", true},
		{"google suffix", "my-google", true},
		{"not a brand", "mysite", false},
		{"partial match", "goo", false},
		{"similar but different", "gooogle", false}, // triple o
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isBrandImpersonation(tt.input)
			if got != tt.want {
				t.Errorf("isBrandImpersonation(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}
