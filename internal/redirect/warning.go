package redirect

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed warning.html
var warningHTML string

// WarningReason represents different warning types
type WarningReason string

const (
	WarningMalware      WarningReason = "malware"
	WarningPhishing     WarningReason = "phishing"
	WarningScam         WarningReason = "scam"
	WarningBlocked      WarningReason = "blocked"
	WarningQuarantined  WarningReason = "quarantined"
	WarningExpired      WarningReason = "expired"
	WarningUserBlocked  WarningReason = "user_blocked"
)

// WarningData holds data for the warning page template
type WarningData struct {
	// Basic info
	ShortCode      string
	TargetURL      string
	TargetDomain   string
	Reason         WarningReason
	ReasonText     string
	ReasonTextEn   string

	// Additional context
	ThreatType     string // For malware: type of threat
	TargetedBrand  string // For phishing: brand being impersonated
	ReportedBy     string // Source of the report (URLhaus, PhishTank, etc.)

	// Appeal info
	CanAppeal      bool
	AppealURL      string
	ReportURL      string

	// Links
	TelegramBotURL string
	HomeURL        string

	// For proceed anyway (only for low-risk cases)
	AllowProceed   bool
	ProceedToken   string
}

// WarningRenderer handles rendering of warning pages
type WarningRenderer struct {
	template  *template.Template
	secretKey []byte // For HMAC signing of continue tokens
}

// WarningRendererConfig holds configuration for the warning renderer
type WarningRendererConfig struct {
	SecretKey string // Secret key for HMAC signing (should be 32+ bytes)
}

// NewWarningRenderer creates a new warning renderer
func NewWarningRenderer() (*WarningRenderer, error) {
	return NewWarningRendererWithConfig(WarningRendererConfig{
		SecretKey: "default-secret-change-in-production",
	})
}

// NewWarningRendererWithConfig creates a warning renderer with custom config
func NewWarningRendererWithConfig(cfg WarningRendererConfig) (*WarningRenderer, error) {
	tmpl, err := template.New("warning").Parse(warningHTML)
	if err != nil {
		return nil, err
	}
	return &WarningRenderer{
		template:  tmpl,
		secretKey: []byte(cfg.SecretKey),
	}, nil
}

// ContinueToken represents a one-time token for bypassing warnings
type ContinueToken struct {
	ShortCode string
	IPHash    string    // Hashed IP for binding token to user
	ExpiresAt time.Time // Token expiration time
}

// GenerateContinueToken creates a signed, one-time token for "continue anyway"
// The token is bound to the short code and IP hash, expires after 5 minutes
func (r *WarningRenderer) GenerateContinueToken(shortCode, ipHash string) string {
	expiresAt := time.Now().Add(5 * time.Minute)

	// Create payload: shortCode:ipHash:expiresUnix
	payload := fmt.Sprintf("%s:%s:%d", shortCode, ipHash, expiresAt.Unix())

	// Sign with HMAC-SHA256
	mac := hmac.New(sha256.New, r.secretKey)
	mac.Write([]byte(payload))
	signature := mac.Sum(nil)

	// Encode: base64(payload).base64(signature[:16])
	encodedPayload := base64.URLEncoding.EncodeToString([]byte(payload))
	encodedSig := base64.URLEncoding.EncodeToString(signature[:16])

	return encodedPayload + "." + encodedSig
}

// ValidateContinueToken validates a continue token
// Returns true if token is valid, not expired, and matches the expected short code and IP
func (r *WarningRenderer) ValidateContinueToken(token, expectedShortCode, ipHash string) bool {
	// Split token into payload and signature
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}

	encodedPayload, encodedSig := parts[0], parts[1]

	// Decode payload
	payloadBytes, err := base64.URLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return false
	}
	payload := string(payloadBytes)

	// Decode expected signature
	expectedSig, err := base64.URLEncoding.DecodeString(encodedSig)
	if err != nil {
		return false
	}

	// Verify signature
	mac := hmac.New(sha256.New, r.secretKey)
	mac.Write(payloadBytes)
	actualSig := mac.Sum(nil)[:16]

	if !hmac.Equal(expectedSig, actualSig) {
		return false
	}

	// Parse payload: shortCode:ipHash:expiresUnix
	payloadParts := strings.SplitN(payload, ":", 3)
	if len(payloadParts) != 3 {
		return false
	}

	tokenShortCode := payloadParts[0]
	tokenIPHash := payloadParts[1]
	expiresUnixStr := payloadParts[2]

	// Validate short code
	if tokenShortCode != expectedShortCode {
		return false
	}

	// Validate IP hash (user binding)
	if tokenIPHash != ipHash {
		return false
	}

	// Validate expiration
	expiresUnix, err := strconv.ParseInt(expiresUnixStr, 10, 64)
	if err != nil {
		return false
	}

	if time.Now().Unix() > expiresUnix {
		return false
	}

	return true
}

// Render renders the warning page to the response writer
func (r *WarningRenderer) Render(w http.ResponseWriter, data WarningData) error {
	// Set reason text based on reason if not already set
	if data.ReasonText == "" {
		data.ReasonText, data.ReasonTextEn = getReasonText(data.Reason)
	}

	// Basic headers
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	// Modern security headers
	// CSP: restrict resources to same origin, allow inline styles for template
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; "+
			"script-src 'self'; "+
			"style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; "+
			"font-src 'self'; "+
			"frame-ancestors 'none'; "+
			"base-uri 'self'; "+
			"form-action 'self'")

	// Prevent MIME sniffing
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// Prevent clickjacking
	w.Header().Set("X-Frame-Options", "DENY")

	// Referrer policy - don't leak the warning page URL
	w.Header().Set("Referrer-Policy", "no-referrer")

	// Permissions policy - disable unnecessary APIs
	w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=(), payment=(), usb=()")

	// Cross-origin isolation
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")

	// Use appropriate status code
	statusCode := http.StatusOK
	switch data.Reason {
	case WarningExpired:
		statusCode = http.StatusGone
	case WarningBlocked, WarningMalware, WarningPhishing:
		statusCode = http.StatusForbidden
	}
	w.WriteHeader(statusCode)

	return r.template.Execute(w, data)
}

// getReasonText returns localized reason text
func getReasonText(reason WarningReason) (string, string) {
	switch reason {
	case WarningMalware:
		return "Эта ссылка была заблокирована, так как ведёт на сайт с вредоносным ПО",
			"This link has been blocked because it leads to a malware distribution site"
	case WarningPhishing:
		return "Эта ссылка была заблокирована, так как ведёт на фишинговый сайт",
			"This link has been blocked because it leads to a phishing site"
	case WarningScam:
		return "Эта ссылка была заблокирована, так как ведёт на мошеннический сайт",
			"This link has been blocked because it leads to a scam site"
	case WarningBlocked:
		return "Эта ссылка была заблокирована администрацией сервиса",
			"This link has been blocked by the service administration"
	case WarningQuarantined:
		return "Эта ссылка находится на проверке и временно недоступна",
			"This link is under review and temporarily unavailable"
	case WarningExpired:
		return "Срок действия этой ссылки истёк",
			"This link has expired"
	case WarningUserBlocked:
		return "Владелец этой ссылки был заблокирован",
			"The owner of this link has been blocked"
	default:
		return "Эта ссылка недоступна",
			"This link is unavailable"
	}
}

// GetWarningIcon returns an appropriate emoji/icon for the warning type
func GetWarningIcon(reason WarningReason) string {
	switch reason {
	case WarningMalware:
		return "virus"
	case WarningPhishing:
		return "fishing"
	case WarningScam:
		return "alert"
	case WarningBlocked:
		return "block"
	case WarningQuarantined:
		return "clock"
	case WarningExpired:
		return "expired"
	case WarningUserBlocked:
		return "user-block"
	default:
		return "warning"
	}
}

// RenderWithContinue renders warning page and auto-generates continue token if allowed
func (r *WarningRenderer) RenderWithContinue(w http.ResponseWriter, data WarningData, clientIP string) error {
	// If proceeding is allowed, generate a continue token
	if data.AllowProceed && data.ShortCode != "" {
		ipHash := HashIPForToken(clientIP)
		data.ProceedToken = r.GenerateContinueToken(data.ShortCode, ipHash)
	}

	return r.Render(w, data)
}

// HashIPForToken creates a short hash of IP for token binding
// This is NOT for privacy/anonymization, just for token binding
func HashIPForToken(ip string) string {
	h := sha256.Sum256([]byte(ip))
	return base64.URLEncoding.EncodeToString(h[:8])
}
