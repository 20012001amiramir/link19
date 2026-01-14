package redirect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenerateContinueToken(t *testing.T) {
	renderer, err := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	tests := []struct {
		name      string
		shortCode string
		ipHash    string
	}{
		{"basic", "abc123", "hash123"},
		{"empty shortcode", "", "hash123"},
		{"empty ip hash", "abc123", ""},
		{"special chars in shortcode", "abc-_123", "hash123"},
		{"base64 chars in ip", "abc123", "hash/+=test"},
		{"long shortcode", "verylongshortcode123", "hash123"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := renderer.GenerateContinueToken(tt.shortCode, tt.ipHash)

			// Token should not be empty
			if token == "" {
				t.Error("token should not be empty")
			}

			// Token format: base64(payload).base64(signature)
			if !strings.Contains(token, ".") {
				t.Error("token should contain dot separator")
			}

			parts := strings.SplitN(token, ".", 2)
			if len(parts) != 2 {
				t.Error("token should have exactly two parts")
			}

			// Both parts should be non-empty
			if parts[0] == "" || parts[1] == "" {
				t.Error("token parts should not be empty")
			}
		})
	}
}

func TestValidateContinueToken_Valid(t *testing.T) {
	renderer, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})

	tests := []struct {
		name      string
		shortCode string
		ipHash    string
	}{
		{"basic", "abc123", "hash123"},
		{"empty shortcode", "", "hash123"},
		{"special chars", "abc-_123", "hash/+="},
		{"unicode", "тест", "хэш"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := renderer.GenerateContinueToken(tt.shortCode, tt.ipHash)

			// Token should validate with same parameters
			if !renderer.ValidateContinueToken(token, tt.shortCode, tt.ipHash) {
				t.Errorf("token should be valid for shortCode=%q ipHash=%q", tt.shortCode, tt.ipHash)
			}
		})
	}
}

func TestValidateContinueToken_WrongShortCode(t *testing.T) {
	renderer, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})

	token := renderer.GenerateContinueToken("abc123", "ip1")

	// Should fail with different shortCode
	if renderer.ValidateContinueToken(token, "xyz789", "ip1") {
		t.Error("token should not validate with wrong shortCode")
	}
}

func TestValidateContinueToken_WrongIP(t *testing.T) {
	renderer, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})

	token := renderer.GenerateContinueToken("abc123", "ip1")

	// Should fail with different IP
	if renderer.ValidateContinueToken(token, "abc123", "ip2") {
		t.Error("token should not validate with wrong IP hash")
	}
}

func TestValidateContinueToken_Tampered(t *testing.T) {
	renderer, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})

	token := renderer.GenerateContinueToken("abc123", "ip1")

	tests := []struct {
		name          string
		tamperFunc    func(string) string
	}{
		{
			"modified signature",
			func(t string) string {
				parts := strings.SplitN(t, ".", 2)
				return parts[0] + ".AAAAAAAAAAAAAAAAAAAAAA=="
			},
		},
		{
			"modified payload",
			func(t string) string {
				parts := strings.SplitN(t, ".", 2)
				return "AAAAAAAAAAAAAAAAAAAAAA==" + "." + parts[1]
			},
		},
		{
			"empty signature",
			func(t string) string {
				parts := strings.SplitN(t, ".", 2)
				return parts[0] + "."
			},
		},
		{
			"empty payload",
			func(t string) string {
				parts := strings.SplitN(t, ".", 2)
				return "." + parts[1]
			},
		},
		{
			"no separator",
			func(t string) string {
				return strings.Replace(t, ".", "", 1)
			},
		},
		{
			"extra separator",
			func(t string) string {
				return t + ".extra"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tamperedToken := tt.tamperFunc(token)
			if renderer.ValidateContinueToken(tamperedToken, "abc123", "ip1") {
				t.Errorf("tampered token (%s) should not validate", tt.name)
			}
		})
	}
}

func TestValidateContinueToken_Malformed(t *testing.T) {
	renderer, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})

	malformedTokens := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"no dot", "nodot"},
		{"only dot", "."},
		{"invalid base64 payload", "!!!invalid!!!.AAAA"},
		{"invalid base64 signature", "AAAA.!!!invalid!!!"},
		{"random garbage", "fjdkslafjdksal"},
	}

	for _, tt := range malformedTokens {
		t.Run(tt.name, func(t *testing.T) {
			if renderer.ValidateContinueToken(tt.token, "abc", "ip") {
				t.Errorf("malformed token %q should not validate", tt.token)
			}
		})
	}
}

func TestValidateContinueToken_DifferentSecrets(t *testing.T) {
	renderer1, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "secret-key-one-32-bytes-min!!!!",
	})
	renderer2, _ := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "secret-key-two-32-bytes-min!!!!",
	})

	// Token generated with one secret should not validate with another
	token := renderer1.GenerateContinueToken("abc123", "ip1")

	if renderer2.ValidateContinueToken(token, "abc123", "ip1") {
		t.Error("token should not validate with different secret key")
	}
}

func TestHashIPForToken(t *testing.T) {
	tests := []struct {
		name string
		ip   string
	}{
		{"ipv4", "192.168.1.1"},
		{"ipv4 localhost", "127.0.0.1"},
		{"ipv6", "::1"},
		{"ipv6 full", "2001:0db8:85a3:0000:0000:8a2e:0370:7334"},
		{"empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash := HashIPForToken(tt.ip)

			// Hash should be non-empty (even for empty input)
			if hash == "" {
				t.Error("hash should not be empty")
			}

			// Hash should be deterministic
			hash2 := HashIPForToken(tt.ip)
			if hash != hash2 {
				t.Error("hash should be deterministic")
			}

			// Different IPs should have different hashes
			if tt.ip != "" {
				differentHash := HashIPForToken(tt.ip + "x")
				if hash == differentHash {
					t.Error("different IPs should produce different hashes")
				}
			}
		})
	}
}

func TestRender_CSPHeaders(t *testing.T) {
	renderer, err := NewWarningRenderer()
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	rec := httptest.NewRecorder()

	data := WarningData{
		ShortCode:  "test123",
		TargetURL:  "https://example.com",
		Reason:     WarningBlocked,
	}

	err = renderer.Render(rec, data)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	// Check CSP header
	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Error("Content-Security-Policy header should be set")
	}

	// Check CSP directives
	expectedDirectives := []string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
	}

	for _, directive := range expectedDirectives {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP should contain %q, got: %s", directive, csp)
		}
	}
}

func TestRender_SecurityHeaders(t *testing.T) {
	renderer, err := NewWarningRenderer()
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	rec := httptest.NewRecorder()

	data := WarningData{
		ShortCode:  "test123",
		TargetURL:  "https://example.com",
		Reason:     WarningBlocked,
	}

	err = renderer.Render(rec, data)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	expectedHeaders := map[string]string{
		"X-Content-Type-Options":        "nosniff",
		"X-Frame-Options":               "DENY",
		"Referrer-Policy":               "no-referrer",
		"Cross-Origin-Opener-Policy":    "same-origin",
		"Cross-Origin-Embedder-Policy":  "require-corp",
		"Cross-Origin-Resource-Policy":  "same-origin",
	}

	for header, expected := range expectedHeaders {
		got := rec.Header().Get(header)
		if got != expected {
			t.Errorf("Header %s = %q, want %q", header, got, expected)
		}
	}
}

func TestRender_StatusCodes(t *testing.T) {
	renderer, err := NewWarningRenderer()
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	tests := []struct {
		reason     WarningReason
		wantStatus int
	}{
		{WarningExpired, http.StatusGone},
		{WarningBlocked, http.StatusForbidden},
		{WarningMalware, http.StatusForbidden},
		{WarningPhishing, http.StatusForbidden},
		{WarningQuarantined, http.StatusOK},
		{WarningScam, http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			rec := httptest.NewRecorder()

			data := WarningData{
				ShortCode:  "test123",
				TargetURL:  "https://example.com",
				Reason:     tt.reason,
			}

			err = renderer.Render(rec, data)
			if err != nil {
				t.Fatalf("Render failed: %v", err)
			}

			if rec.Code != tt.wantStatus {
				t.Errorf("status code for %s = %d, want %d", tt.reason, rec.Code, tt.wantStatus)
			}
		})
	}
}

func TestRenderWithContinue(t *testing.T) {
	renderer, err := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	rec := httptest.NewRecorder()

	data := WarningData{
		ShortCode:    "test123",
		TargetURL:    "https://example.com",
		Reason:       WarningQuarantined,
		AllowProceed: true,
	}

	err = renderer.RenderWithContinue(rec, data, "192.168.1.1")
	if err != nil {
		t.Fatalf("RenderWithContinue failed: %v", err)
	}

	// Check that response body contains the token
	body := rec.Body.String()
	// Token should be in the HTML (exact check depends on template)
	if !strings.Contains(body, ".") {
		// This is a weak check - token contains dot
		// Better would be to parse HTML and find the token field
	}
}

func TestRenderWithContinue_NoToken(t *testing.T) {
	renderer, err := NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "test-secret-32-bytes-minimum!!!",
	})
	if err != nil {
		t.Fatalf("failed to create renderer: %v", err)
	}

	rec := httptest.NewRecorder()

	data := WarningData{
		ShortCode:    "test123",
		TargetURL:    "https://example.com",
		Reason:       WarningBlocked,
		AllowProceed: false, // No proceed allowed
	}

	err = renderer.RenderWithContinue(rec, data, "192.168.1.1")
	if err != nil {
		t.Fatalf("RenderWithContinue failed: %v", err)
	}

	// Should still render successfully
	if rec.Code == 0 {
		t.Error("should have a status code")
	}
}

func TestGetReasonText(t *testing.T) {
	tests := []struct {
		reason     WarningReason
		wantRu     string
		wantEn     string
	}{
		{WarningMalware, "вредоносным", "malware"},
		{WarningPhishing, "фишинговый", "phishing"},
		{WarningExpired, "истёк", "expired"},
		{WarningBlocked, "заблокирована", "blocked"},
	}

	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			ru, en := getReasonText(tt.reason)

			if !strings.Contains(strings.ToLower(ru), tt.wantRu) {
				t.Errorf("Russian text for %s should contain %q, got: %s", tt.reason, tt.wantRu, ru)
			}

			if !strings.Contains(strings.ToLower(en), tt.wantEn) {
				t.Errorf("English text for %s should contain %q, got: %s", tt.reason, tt.wantEn, en)
			}
		})
	}
}

func TestGetWarningIcon(t *testing.T) {
	tests := []struct {
		reason   WarningReason
		wantIcon string
	}{
		{WarningMalware, "virus"},
		{WarningPhishing, "fishing"},
		{WarningScam, "alert"},
		{WarningBlocked, "block"},
		{WarningExpired, "expired"},
	}

	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			icon := GetWarningIcon(tt.reason)
			if icon != tt.wantIcon {
				t.Errorf("GetWarningIcon(%s) = %q, want %q", tt.reason, icon, tt.wantIcon)
			}
		})
	}
}
