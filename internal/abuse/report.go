package abuse

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"redirectpro/internal/alerting"
	"redirectpro/internal/privacy"

	"github.com/redis/go-redis/v9"
)

// ReportReason represents reasons for abuse reports
type ReportReason string

const (
	ReasonPhishing ReportReason = "phishing"
	ReasonMalware  ReportReason = "malware"
	ReasonSpam     ReportReason = "spam"
	ReasonScam     ReportReason = "scam"
	ReasonOther    ReportReason = "other"
)

// ValidReasons contains all valid report reasons
var ValidReasons = map[ReportReason]bool{
	ReasonPhishing: true,
	ReasonMalware:  true,
	ReasonSpam:     true,
	ReasonScam:     true,
	ReasonOther:    true,
}

// ReportRequest represents an incoming abuse report
type ReportRequest struct {
	ShortCode   string `json:"short_code"`
	Reason      string `json:"reason"` // phishing, malware, spam, scam, other
	Description string `json:"description,omitempty"`
	Email       string `json:"email,omitempty"` // Optional contact email
}

// ReportResponse is the response to a report submission
type ReportResponse struct {
	Status     string `json:"status"`
	ReportID   string `json:"report_id,omitempty"`
	Message    string `json:"message,omitempty"`
	MessageRu  string `json:"message_ru,omitempty"`
}

// ReportHandler handles abuse report submissions
type ReportHandler struct {
	db        *sql.DB
	redis     *redis.Client
	alerter   *alerting.TelegramAlerter
	ipHasher  *privacy.IPHasher

	// Rate limiting configuration
	maxReportsPerHour int
}

// ReportHandlerConfig holds configuration for the report handler
type ReportHandlerConfig struct {
	DB                *sql.DB
	Redis             *redis.Client
	Alerter           *alerting.TelegramAlerter
	IPHasher          *privacy.IPHasher
	MaxReportsPerHour int
}

// NewReportHandler creates a new report handler
func NewReportHandler(cfg ReportHandlerConfig) *ReportHandler {
	if cfg.MaxReportsPerHour == 0 {
		cfg.MaxReportsPerHour = 5
	}

	return &ReportHandler{
		db:                cfg.DB,
		redis:             cfg.Redis,
		alerter:           cfg.Alerter,
		ipHasher:          cfg.IPHasher,
		maxReportsPerHour: cfg.MaxReportsPerHour,
	}
}

// HandleReport handles POST /api/report endpoint
func (h *ReportHandler) HandleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx := r.Context()

	// Get client IP
	clientIP := getClientIP(r)
	ipHash := ""
	if h.ipHasher != nil {
		ipHash = h.ipHasher.Hash(clientIP)
	} else {
		// Fallback: simple hash
		ipHash = simpleHash(clientIP)
	}

	// Rate limit check
	if h.isRateLimited(ctx, ipHash) {
		h.jsonResponse(w, http.StatusTooManyRequests, ReportResponse{
			Status:    "error",
			Message:   "Too many reports. Please try again later.",
			MessageRu: "Слишком много отчётов. Попробуйте позже.",
		})
		return
	}

	// Parse request
	var req ReportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.jsonResponse(w, http.StatusBadRequest, ReportResponse{
			Status:    "error",
			Message:   "Invalid request format",
			MessageRu: "Неверный формат запроса",
		})
		return
	}

	// Validate request
	if err := h.validateReport(&req); err != nil {
		h.jsonResponse(w, http.StatusBadRequest, ReportResponse{
			Status:    "error",
			Message:   err.Error(),
			MessageRu: translateError(err),
		})
		return
	}

	// Save report to database
	reportID, err := h.saveReport(ctx, &req, ipHash)
	if err != nil {
		log.Printf("[ReportHandler] Failed to save report: %v", err)
		h.jsonResponse(w, http.StatusInternalServerError, ReportResponse{
			Status:    "error",
			Message:   "Failed to submit report",
			MessageRu: "Не удалось отправить отчёт",
		})
		return
	}

	// Mark rate limit
	h.markReportSent(ctx, ipHash)

	// Send alert to admins
	if h.alerter != nil {
		h.alerter.AlertAbuseReport(ctx, req.ShortCode, req.Reason)
	}

	log.Printf("[ReportHandler] Report submitted: code=%s reason=%s id=%s", req.ShortCode, req.Reason, reportID)

	h.jsonResponse(w, http.StatusCreated, ReportResponse{
		Status:    "received",
		ReportID:  reportID,
		Message:   "Thank you for your report. We will review it shortly.",
		MessageRu: "Спасибо за ваш отчёт. Мы рассмотрим его в ближайшее время.",
	})
}

// validateReport validates the report request
func (h *ReportHandler) validateReport(req *ReportRequest) error {
	// Validate short code
	req.ShortCode = strings.TrimSpace(req.ShortCode)
	if req.ShortCode == "" {
		return fmt.Errorf("short code is required")
	}
	if len(req.ShortCode) > 20 {
		return fmt.Errorf("invalid short code")
	}

	// Validate reason
	reason := ReportReason(strings.ToLower(strings.TrimSpace(req.Reason)))
	if !ValidReasons[reason] {
		return fmt.Errorf("invalid reason. Valid reasons: phishing, malware, spam, scam, other")
	}
	req.Reason = string(reason)

	// Sanitize description
	req.Description = strings.TrimSpace(req.Description)
	if len(req.Description) > 2000 {
		req.Description = req.Description[:2000]
	}

	// Validate email if provided
	req.Email = strings.TrimSpace(req.Email)
	if req.Email != "" && len(req.Email) > 255 {
		req.Email = ""
	}

	return nil
}

// saveReport saves the report to database
func (h *ReportHandler) saveReport(ctx context.Context, req *ReportRequest, ipHash string) (string, error) {
	if h.db == nil {
		// Return mock ID if no DB configured
		return fmt.Sprintf("mock-%d", time.Now().Unix()), nil
	}

	var reportID string
	err := h.db.QueryRowContext(ctx, `
		INSERT INTO abuse_reports (short_code, reason, description, reporter_email, reporter_ip_hash, reporter_type, status)
		VALUES ($1, $2, $3, $4, $5, 'anonymous', 'pending')
		RETURNING id
	`, req.ShortCode, req.Reason, req.Description, req.Email, ipHash).Scan(&reportID)

	if err != nil {
		return "", fmt.Errorf("failed to insert report: %w", err)
	}

	return reportID, nil
}

// isRateLimited checks if IP has exceeded report rate limit
func (h *ReportHandler) isRateLimited(ctx context.Context, ipHash string) bool {
	if h.redis == nil {
		return false
	}

	key := fmt.Sprintf("ratelimit:report:%s", ipHash)
	count, err := h.redis.Get(ctx, key).Int()
	if err != nil && err != redis.Nil {
		log.Printf("[ReportHandler] Redis error checking rate limit: %v", err)
		return false
	}

	return count >= h.maxReportsPerHour
}

// markReportSent increments rate limit counter
func (h *ReportHandler) markReportSent(ctx context.Context, ipHash string) {
	if h.redis == nil {
		return
	}

	key := fmt.Sprintf("ratelimit:report:%s", ipHash)
	pipe := h.redis.Pipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, time.Hour)
	_, err := pipe.Exec(ctx)
	if err != nil {
		log.Printf("[ReportHandler] Redis error marking rate limit: %v", err)
	}
}

// jsonResponse sends a JSON response
func (h *ReportHandler) jsonResponse(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// Note: getClientIP is defined in middleware.go and used here

// simpleHash creates a simple hash without Redis-based salt
func simpleHash(s string) string {
	h := sha256.Sum256([]byte(s + "static-salt"))
	return hex.EncodeToString(h[:])[:16]
}

// translateError provides Russian translation for common errors
func translateError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "short code is required"):
		return "Код ссылки обязателен"
	case strings.Contains(msg, "invalid short code"):
		return "Неверный код ссылки"
	case strings.Contains(msg, "invalid reason"):
		return "Неверная причина. Допустимые: phishing, malware, spam, scam, other"
	default:
		return msg
	}
}
