package admin

import (
	"strings"
	"testing"
)

func TestGenerateTOTPSecret(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret() error = %v", err)
	}

	// Secret should be base32 encoded (32 chars for 20 byte secret)
	if len(secret) != 32 {
		t.Errorf("GenerateTOTPSecret() returned secret with length %d, want 32", len(secret))
	}

	// Should be valid base32 characters
	for _, c := range secret {
		if !((c >= 'A' && c <= 'Z') || (c >= '2' && c <= '7')) {
			t.Errorf("GenerateTOTPSecret() returned invalid base32 character: %c", c)
		}
	}
}

func TestGenerateTOTPURL(t *testing.T) {
	secret := "JBSWY3DPEHPK3PXP"
	username := "testuser"

	url := GenerateTOTPURL(secret, username)

	// Check that URL contains required parts
	if len(url) == 0 {
		t.Error("GenerateTOTPURL() returned empty string")
	}

	// Should contain otpauth scheme
	if url[:10] != "otpauth://" {
		t.Errorf("GenerateTOTPURL() should start with otpauth://, got %q", url[:10])
	}

	// Should contain the secret
	if !strings.Contains(url, secret) {
		t.Errorf("GenerateTOTPURL() should contain secret %q", secret)
	}

	// Should contain the username
	if !strings.Contains(url, username) {
		t.Errorf("GenerateTOTPURL() should contain username %q", username)
	}
}

func TestValidateTOTP(t *testing.T) {
	// Test wrong length
	secret := "JBSWY3DPEHPK3PXP"

	if ValidateTOTP(secret, "12345") {
		t.Errorf("ValidateTOTP() = true for 5-digit code, want false")
	}

	if ValidateTOTP(secret, "1234567") {
		t.Errorf("ValidateTOTP() = true for 7-digit code, want false")
	}

	// Test empty/invalid secret
	if ValidateTOTP("", "123456") {
		t.Errorf("ValidateTOTP() = true for empty secret, want false")
	}
}

func TestValidateTOTP_SelfConsistency(t *testing.T) {
	// Generate a secret and verify that the same TOTP implementation
	// produces consistent results
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret() error = %v", err)
	}

	// We can't test actual code validation without generating a code,
	// but we can verify the function doesn't panic and handles edge cases
	_ = ValidateTOTP(secret, "000000")
	_ = ValidateTOTP(secret, "999999")
}

func TestGenerateBackupCodes(t *testing.T) {
	codes, err := GenerateBackupCodes(10)
	if err != nil {
		t.Fatalf("GenerateBackupCodes() error = %v", err)
	}

	if len(codes) != 10 {
		t.Errorf("GenerateBackupCodes(10) returned %d codes, want 10", len(codes))
	}

	// Check format: XXXX-XXXX
	for _, code := range codes {
		if len(code) != 9 || code[4] != '-' {
			t.Errorf("GenerateBackupCodes() returned code with invalid format: %q", code)
		}
	}

	// Check uniqueness
	seen := make(map[string]bool)
	for _, code := range codes {
		if seen[code] {
			t.Errorf("GenerateBackupCodes() returned duplicate code: %q", code)
		}
		seen[code] = true
	}
}

func TestValidateBackupCode(t *testing.T) {
	codes := []string{"ABCD-1234", "EFGH-5678", "IJKL-9012"}

	tests := []struct {
		input     string
		wantValid bool
		wantIndex int
	}{
		{"ABCD-1234", true, 0},
		{"abcd-1234", true, 0}, // case insensitive
		{"EFGH-5678", true, 1},
		{"IJKL-9012", true, 2},
		{"XXXX-0000", false, -1},
		{"", false, -1},
	}

	for _, tt := range tests {
		valid, index := ValidateBackupCode(tt.input, codes)
		if valid != tt.wantValid {
			t.Errorf("ValidateBackupCode(%q) valid = %v, want %v", tt.input, valid, tt.wantValid)
		}
		if index != tt.wantIndex {
			t.Errorf("ValidateBackupCode(%q) index = %d, want %d", tt.input, index, tt.wantIndex)
		}
	}
}

func TestGenerateSecureSessionID(t *testing.T) {
	id, err := GenerateSecureSessionID()
	if err != nil {
		t.Fatalf("GenerateSecureSessionID() error = %v", err)
	}

	// Should be base64 encoded 32 bytes (43-44 chars with URL encoding)
	if len(id) < 40 {
		t.Errorf("GenerateSecureSessionID() returned short ID: %d chars", len(id))
	}

	// Generate another and ensure uniqueness
	id2, _ := GenerateSecureSessionID()
	if id == id2 {
		t.Error("GenerateSecureSessionID() returned duplicate IDs")
	}
}
