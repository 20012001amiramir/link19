package admin

import (
	"context"
	"encoding/json"
	"net/http"

	"redirectpro/internal/storage"
	"redirectpro/pkg/logger"
)

// AuditLogger handles logging admin actions to the audit_log table
type AuditLogger struct {
	db  *storage.PostgresDB
	log *logger.Logger
}

// NewAuditLogger creates a new audit logger
func NewAuditLogger(db *storage.PostgresDB, log *logger.Logger) *AuditLogger {
	return &AuditLogger{
		db:  db,
		log: log,
	}
}

// AuditEntry represents an audit log entry
type AuditEntry struct {
	EntityType string      // link, user, report, admin, etc.
	EntityID   string      // ID of the entity
	Action     string      // create, update, delete, block, unblock, etc.
	ActorType  string      // admin, system
	ActorID    int64       // Admin user ID
	OldState   interface{} // Previous state (will be JSON-serialized)
	NewState   interface{} // New state (will be JSON-serialized)
	Reason     string      // Optional reason for the action
	IPAddress  string      // IP address of the actor
	UserAgent  string      // User agent of the actor
}

// Log writes an audit entry to the database
func (a *AuditLogger) Log(ctx context.Context, entry AuditEntry) error {
	// Serialize states to JSON
	var oldStateJSON, newStateJSON []byte
	var err error

	if entry.OldState != nil {
		oldStateJSON, err = json.Marshal(entry.OldState)
		if err != nil {
			a.log.Error("Failed to marshal old state for audit: %v", err)
			oldStateJSON = []byte("{}")
		}
	}

	if entry.NewState != nil {
		newStateJSON, err = json.Marshal(entry.NewState)
		if err != nil {
			a.log.Error("Failed to marshal new state for audit: %v", err)
			newStateJSON = []byte("{}")
		}
	}

	// Insert into audit_log
	err = a.db.InsertAuditLog(
		entry.EntityType,
		entry.EntityID,
		entry.Action,
		entry.ActorType,
		entry.ActorID,
		oldStateJSON,
		newStateJSON,
		entry.Reason,
		entry.IPAddress,
		entry.UserAgent,
	)

	if err != nil {
		a.log.Error("Failed to write audit log: %v", err)
		return err
	}

	return nil
}

// LogFromRequest is a convenience method that extracts context from HTTP request
func (a *AuditLogger) LogFromRequest(r *http.Request, entry AuditEntry) error {
	// Get admin from context
	admin := GetAdminFromContext(r.Context())
	if admin != nil {
		entry.ActorID = int64(admin.ID)
		entry.ActorType = "admin"
	} else {
		entry.ActorType = "system"
	}

	// Extract IP and User-Agent
	entry.IPAddress = getClientIP(r)
	entry.UserAgent = r.UserAgent()

	return a.Log(r.Context(), entry)
}

// LogLinkAction logs a link-related action
func (a *AuditLogger) LogLinkAction(r *http.Request, shortCode, action string, oldState, newState interface{}, reason string) {
	_ = a.LogFromRequest(r, AuditEntry{
		EntityType: "link",
		EntityID:   shortCode,
		Action:     action,
		OldState:   oldState,
		NewState:   newState,
		Reason:     reason,
	})
}

// LogUserAction logs a user-related action
func (a *AuditLogger) LogUserAction(r *http.Request, userID int64, action string, oldState, newState interface{}, reason string) {
	_ = a.LogFromRequest(r, AuditEntry{
		EntityType: "user",
		EntityID:   formatInt64(userID),
		Action:     action,
		OldState:   oldState,
		NewState:   newState,
		Reason:     reason,
	})
}

// LogReportAction logs a report-related action
func (a *AuditLogger) LogReportAction(r *http.Request, reportID, action string, oldState, newState interface{}, note string) {
	_ = a.LogFromRequest(r, AuditEntry{
		EntityType: "report",
		EntityID:   reportID,
		Action:     action,
		OldState:   oldState,
		NewState:   newState,
		Reason:     note,
	})
}

// LogAdminAction logs an admin-related action (login, logout, 2FA setup, etc.)
func (a *AuditLogger) LogAdminAction(r *http.Request, adminID int, action string, details interface{}) {
	_ = a.LogFromRequest(r, AuditEntry{
		EntityType: "admin",
		EntityID:   formatInt(adminID),
		Action:     action,
		NewState:   details,
	})
}

// LogServerAction logs a server-related action (restart, update, etc.)
func (a *AuditLogger) LogServerAction(r *http.Request, action string, details interface{}) {
	_ = a.LogFromRequest(r, AuditEntry{
		EntityType: "server",
		EntityID:   "api",
		Action:     action,
		NewState:   details,
	})
}

func formatInt64(n int64) string {
	// Simple int64 to string conversion
	if n == 0 {
		return "0"
	}

	var result []byte
	negative := n < 0
	if negative {
		n = -n
	}

	for n > 0 {
		result = append([]byte{byte('0' + n%10)}, result...)
		n /= 10
	}

	if negative {
		result = append([]byte{'-'}, result...)
	}

	return string(result)
}

func formatInt(n int) string {
	return formatInt64(int64(n))
}
