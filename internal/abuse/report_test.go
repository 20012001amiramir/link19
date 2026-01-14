package abuse

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// =====================================
// ReportHandler Creation Tests
// =====================================

func TestNewReportHandler_Defaults(t *testing.T) {
	config := ReportHandlerConfig{
		DB:                nil,
		Redis:             nil,
		Alerter:           nil,
		IPHasher:          nil,
		MaxReportsPerHour: 0, // Should default to 5
	}

	handler := NewReportHandler(config)

	if handler == nil {
		t.Fatal("NewReportHandler() should not return nil")
	}
}

func TestNewReportHandler_CustomMaxReports(t *testing.T) {
	config := ReportHandlerConfig{
		MaxReportsPerHour: 10,
	}

	handler := NewReportHandler(config)

	if handler == nil {
		t.Fatal("NewReportHandler() should not return nil")
	}
}

// =====================================
// ValidateReport Tests
// =====================================

func TestValidateReport_ValidReasons(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	validReasons := []string{
		"phishing",
		"malware",
		"spam",
		"scam",
		"other",
		"PHISHING",   // Uppercase
		"Malware",    // Mixed case
		"  spam  ",   // With whitespace
	}

	for _, reason := range validReasons {
		t.Run(reason, func(t *testing.T) {
			req := &ReportRequest{
				ShortCode: "test123",
				Reason:    reason,
			}

			err := handler.validateReport(req)
			if err != nil {
				t.Errorf("validateReport() with reason %q should not error: %v", reason, err)
			}
		})
	}
}

func TestValidateReport_InvalidReasons(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	invalidReasons := []string{
		"",
		"invalid",
		"hacking",
		"virus",
		"bad",
		"123",
	}

	for _, reason := range invalidReasons {
		t.Run(reason, func(t *testing.T) {
			req := &ReportRequest{
				ShortCode: "test123",
				Reason:    reason,
			}

			err := handler.validateReport(req)
			if err == nil {
				t.Errorf("validateReport() with invalid reason %q should error", reason)
			}
		})
	}
}

func TestValidateReport_ShortCode(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	tests := []struct {
		name      string
		shortCode string
		wantErr   bool
	}{
		{"valid code", "abc123", false},
		{"empty code", "", true},
		{"whitespace only", "   ", true},
		{"too long code", strings.Repeat("a", 25), true},
		{"max length code", strings.Repeat("a", 20), false},
		{"with whitespace", "  abc123  ", false}, // Should be trimmed
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &ReportRequest{
				ShortCode: tt.shortCode,
				Reason:    "phishing",
			}

			err := handler.validateReport(req)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateReport() with shortCode %q error = %v, wantErr %v",
					tt.shortCode, err, tt.wantErr)
			}
		})
	}
}

func TestValidateReport_Description(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	tests := []struct {
		name        string
		description string
		wantLen     int
	}{
		{"empty", "", 0},
		{"short", "Test description", 16},
		{"with whitespace", "  test  ", 4}, // Should be trimmed
		{"max length", strings.Repeat("a", 2000), 2000},
		{"over max length", strings.Repeat("a", 3000), 2000}, // Should be truncated
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &ReportRequest{
				ShortCode:   "test123",
				Reason:      "phishing",
				Description: tt.description,
			}

			err := handler.validateReport(req)
			if err != nil {
				t.Fatalf("validateReport() should not error: %v", err)
			}

			if len(req.Description) != tt.wantLen {
				t.Errorf("Description length = %d, want %d", len(req.Description), tt.wantLen)
			}
		})
	}
}

func TestValidateReport_Email(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	tests := []struct {
		name      string
		email     string
		wantEmail string
	}{
		{"empty", "", ""},
		{"valid", "test@example.com", "test@example.com"},
		{"with whitespace", "  test@example.com  ", "test@example.com"},
		{"too long", strings.Repeat("a", 300) + "@example.com", ""}, // Should be cleared
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &ReportRequest{
				ShortCode: "test123",
				Reason:    "phishing",
				Email:     tt.email,
			}

			err := handler.validateReport(req)
			if err != nil {
				t.Fatalf("validateReport() should not error: %v", err)
			}

			if req.Email != tt.wantEmail {
				t.Errorf("Email = %q, want %q", req.Email, tt.wantEmail)
			}
		})
	}
}

// =====================================
// HandleReport HTTP Tests
// =====================================

func TestHandleReport_MethodNotAllowed(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	methods := []string{"GET", "PUT", "DELETE", "PATCH"}

	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/api/report", nil)
			rec := httptest.NewRecorder()

			handler.HandleReport(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("HandleReport() with %s status = %d, want %d",
					method, rec.Code, http.StatusMethodNotAllowed)
			}
		})
	}
}

func TestHandleReport_InvalidJSON(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	invalidBodies := []string{
		"",
		"not json",
		"{invalid}",
		"[1,2,3]",
		"{\"incomplete\":",
	}

	for _, body := range invalidBodies {
		t.Run(body, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/report", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			handler.HandleReport(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("HandleReport() with body %q status = %d, want %d",
					body, rec.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestHandleReport_MissingFields(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	tests := []struct {
		name string
		body map[string]string
	}{
		{"missing short_code", map[string]string{"reason": "phishing"}},
		{"missing reason", map[string]string{"short_code": "test123"}},
		{"empty short_code", map[string]string{"short_code": "", "reason": "phishing"}},
		{"empty reason", map[string]string{"short_code": "test123", "reason": ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodyBytes, _ := json.Marshal(tt.body)
			req := httptest.NewRequest("POST", "/api/report", bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			handler.HandleReport(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("HandleReport() with %s status = %d, want %d",
					tt.name, rec.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestHandleReport_ValidReport(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{
		DB:       nil, // Will return mock ID
		Redis:    nil, // No rate limiting
		Alerter:  nil, // No alerts
		IPHasher: nil, // Will use simple hash
	})

	body := map[string]string{
		"short_code":  "test123",
		"reason":      "phishing",
		"description": "This link looks suspicious",
		"email":       "reporter@example.com",
	}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest("POST", "/api/report", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.168.1.1:12345"
	rec := httptest.NewRecorder()

	handler.HandleReport(rec, req)

	if rec.Code != http.StatusCreated {
		t.Errorf("HandleReport() status = %d, want %d", rec.Code, http.StatusCreated)
	}

	// Check response body
	var resp ReportResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	if resp.Status != "received" {
		t.Errorf("Response status = %q, want %q", resp.Status, "received")
	}

	if resp.ReportID == "" {
		t.Error("Response should include report_id")
	}
}

func TestHandleReport_InvalidReason(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	body := map[string]string{
		"short_code": "test123",
		"reason":     "invalid_reason",
	}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest("POST", "/api/report", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleReport(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("HandleReport() with invalid reason status = %d, want %d",
			rec.Code, http.StatusBadRequest)
	}
}

// =====================================
// ReportResponse Tests
// =====================================

func TestHandleReport_ResponseFormat(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	body := map[string]string{
		"short_code": "test123",
		"reason":     "phishing",
	}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest("POST", "/api/report", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleReport(rec, req)

	// Response should be JSON
	contentType := rec.Header().Get("Content-Type")
	if contentType != "application/json" {
		t.Errorf("Content-Type = %q, want %q", contentType, "application/json")
	}

	// Response should be valid JSON
	var resp ReportResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Errorf("Response should be valid JSON: %v", err)
	}
}

func TestHandleReport_BilingualMessages(t *testing.T) {
	handler := NewReportHandler(ReportHandlerConfig{})

	// Test error response has both languages
	body := map[string]string{
		"short_code": "",
		"reason":     "phishing",
	}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest("POST", "/api/report", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleReport(rec, req)

	var resp ReportResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	// Should have both English and Russian messages
	if resp.Message == "" {
		t.Error("Response should have English message")
	}
	if resp.MessageRu == "" {
		t.Error("Response should have Russian message")
	}
}

// =====================================
// IP Extraction Tests
// =====================================

func TestGetClientIP_RemoteAddr(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/report", nil)
	req.RemoteAddr = "192.168.1.1:12345"

	ip := getClientIP(req)

	if ip != "192.168.1.1:12345" {
		t.Errorf("getClientIP() = %q, want %q", ip, "192.168.1.1:12345")
	}
}

func TestGetClientIP_CFConnectingIP(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/report", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("CF-Connecting-IP", "203.0.113.1")

	ip := getClientIP(req)

	if ip != "203.0.113.1" {
		t.Errorf("getClientIP() with CF-Connecting-IP = %q, want %q", ip, "203.0.113.1")
	}
}

func TestGetClientIP_XForwardedFor(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/report", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.1, 10.0.0.2")

	ip := getClientIP(req)

	// Should get first IP from X-Forwarded-For
	if ip != "203.0.113.1" {
		t.Errorf("getClientIP() with X-Forwarded-For = %q, want %q", ip, "203.0.113.1")
	}
}

func TestGetClientIP_XRealIP(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/report", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	req.Header.Set("X-Real-IP", "203.0.113.1")

	ip := getClientIP(req)

	if ip != "203.0.113.1" {
		t.Errorf("getClientIP() with X-Real-IP = %q, want %q", ip, "203.0.113.1")
	}
}

func TestGetClientIP_Priority(t *testing.T) {
	// CF-Connecting-IP should take priority over X-Forwarded-For
	req := httptest.NewRequest("POST", "/api/report", nil)
	req.Header.Set("CF-Connecting-IP", "1.1.1.1")
	req.Header.Set("X-Forwarded-For", "2.2.2.2")
	req.Header.Set("X-Real-IP", "3.3.3.3")
	req.RemoteAddr = "4.4.4.4:12345"

	ip := getClientIP(req)

	if ip != "1.1.1.1" {
		t.Errorf("getClientIP() should prioritize CF-Connecting-IP, got %q", ip)
	}
}

// =====================================
// Simple Hash Tests
// =====================================

func TestSimpleHash_Deterministic(t *testing.T) {
	input := "test-input"

	hash1 := simpleHash(input)
	hash2 := simpleHash(input)

	if hash1 != hash2 {
		t.Error("simpleHash() should be deterministic")
	}
}

func TestSimpleHash_DifferentInputs(t *testing.T) {
	hash1 := simpleHash("input1")
	hash2 := simpleHash("input2")

	if hash1 == hash2 {
		t.Error("Different inputs should produce different hashes")
	}
}

func TestSimpleHash_Length(t *testing.T) {
	hash := simpleHash("test")

	if len(hash) != 16 {
		t.Errorf("simpleHash() length = %d, want 16", len(hash))
	}
}

// =====================================
// TranslateError Tests
// =====================================

func TestTranslateError_KnownErrors(t *testing.T) {
	tests := []struct {
		errMsg  string
		wantRu  string
	}{
		{"short code is required", "Код ссылки обязателен"},
		{"invalid short code", "Неверный код ссылки"},
		{"invalid reason", "Неверная причина"},
	}

	for _, tt := range tests {
		t.Run(tt.errMsg, func(t *testing.T) {
			err := &testError{msg: tt.errMsg}
			ru := translateError(err)

			if ru != tt.wantRu {
				t.Errorf("translateError(%q) = %q, want %q", tt.errMsg, ru, tt.wantRu)
			}
		})
	}
}

func TestTranslateError_UnknownError(t *testing.T) {
	err := &testError{msg: "some unknown error"}
	ru := translateError(err)

	// Should return the original message for unknown errors
	if ru != "some unknown error" {
		t.Errorf("translateError() for unknown error = %q, want original message", ru)
	}
}

// Helper for testing
type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

// =====================================
// ValidReasons Tests
// =====================================

func TestValidReasons_Map(t *testing.T) {
	// Verify all expected reasons are in the map
	expectedReasons := []ReportReason{
		ReasonPhishing,
		ReasonMalware,
		ReasonSpam,
		ReasonScam,
		ReasonOther,
	}

	for _, reason := range expectedReasons {
		if !ValidReasons[reason] {
			t.Errorf("ValidReasons should include %q", reason)
		}
	}
}

func TestValidReasons_Count(t *testing.T) {
	// Should have exactly 5 valid reasons
	if len(ValidReasons) != 5 {
		t.Errorf("ValidReasons should have 5 entries, got %d", len(ValidReasons))
	}
}
