package admin

import (
	"context"
	"net/http"
	"sync"
)

// Permission represents a single permission
type Permission string

// Available permissions
const (
	PermLinksView      Permission = "links.view"
	PermLinksEdit      Permission = "links.edit"
	PermLinksDelete    Permission = "links.delete"
	PermLinksBlock     Permission = "links.block"
	PermUsersView      Permission = "users.view"
	PermUsersBlock     Permission = "users.block"
	PermUsersPremium   Permission = "users.premium"
	PermReportsView    Permission = "reports.view"
	PermReportsResolve Permission = "reports.resolve"
	PermAppealsView    Permission = "appeals.view"
	PermAppealsDecide  Permission = "appeals.decide"
	PermExportData     Permission = "export.data"
	PermServerManage   Permission = "server.manage"
	PermAdminManage    Permission = "admin.manage"
	PermAuditView      Permission = "audit.view"
)

// Role represents an admin role
type Role string

const (
	RoleSuperAdmin Role = "super_admin"
	RoleAdmin      Role = "admin"
	RoleModerator  Role = "moderator"
	RoleViewer     Role = "viewer"
)

// AuthenticatedAdmin represents an admin user
type AuthenticatedAdmin struct {
	ID            int
	Username      string
	PasswordHash  string
	Email         string
	Role          Role
	IsActive      bool
	TOTPSecret    string
	TOTPEnabled   bool
	BackupCodes   []string
	LastLoginAt   *string
	LastLoginIP   string
	LoginAttempts int
	LockedUntil   *string
}

// Context key for admin user
type adminContextKey struct{}

// permissionsCache caches role permissions for fast lookup
var (
	permissionsCache = make(map[Role]map[Permission]bool)
	permissionsMu    sync.RWMutex
)

func init() {
	// Initialize permission cache from predefined roles
	initPermissions()
}

func initPermissions() {
	permissionsMu.Lock()
	defer permissionsMu.Unlock()

	// Super admin has all permissions
	permissionsCache[RoleSuperAdmin] = map[Permission]bool{
		PermLinksView:      true,
		PermLinksEdit:      true,
		PermLinksDelete:    true,
		PermLinksBlock:     true,
		PermUsersView:      true,
		PermUsersBlock:     true,
		PermUsersPremium:   true,
		PermReportsView:    true,
		PermReportsResolve: true,
		PermAppealsView:    true,
		PermAppealsDecide:  true,
		PermExportData:     true,
		PermServerManage:   true,
		PermAdminManage:    true,
		PermAuditView:      true,
	}

	// Admin has most permissions except server/admin management
	permissionsCache[RoleAdmin] = map[Permission]bool{
		PermLinksView:      true,
		PermLinksEdit:      true,
		PermLinksDelete:    true,
		PermLinksBlock:     true,
		PermUsersView:      true,
		PermUsersBlock:     true,
		PermUsersPremium:   true,
		PermReportsView:    true,
		PermReportsResolve: true,
		PermAppealsView:    true,
		PermAppealsDecide:  true,
		PermExportData:     true,
		PermAuditView:      true,
	}

	// Moderator can review and block
	permissionsCache[RoleModerator] = map[Permission]bool{
		PermLinksView:      true,
		PermLinksBlock:     true,
		PermReportsView:    true,
		PermReportsResolve: true,
		PermAppealsView:    true,
		PermAppealsDecide:  true,
	}

	// Viewer is read-only
	permissionsCache[RoleViewer] = map[Permission]bool{
		PermLinksView:   true,
		PermUsersView:   true,
		PermReportsView: true,
		PermAppealsView: true,
	}
}

// HasPermission checks if a role has a specific permission
func HasPermission(role Role, perm Permission) bool {
	permissionsMu.RLock()
	defer permissionsMu.RUnlock()

	if perms, ok := permissionsCache[role]; ok {
		return perms[perm]
	}
	return false
}

// RequirePermission creates a middleware that checks for a specific permission
func RequirePermission(perm Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admin := GetAdminFromContext(r.Context())
			if admin == nil {
				http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
				return
			}

			if !HasPermission(admin.Role, perm) {
				http.Error(w, `{"error":"Forbidden: insufficient permissions"}`, http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireAnyPermission creates a middleware that checks for any of the given permissions
func RequireAnyPermission(perms ...Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admin := GetAdminFromContext(r.Context())
			if admin == nil {
				http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
				return
			}

			for _, perm := range perms {
				if HasPermission(admin.Role, perm) {
					next.ServeHTTP(w, r)
					return
				}
			}

			http.Error(w, `{"error":"Forbidden: insufficient permissions"}`, http.StatusForbidden)
		})
	}
}

// SetAdminInContext adds admin user to request context
func SetAdminInContext(ctx context.Context, admin *AuthenticatedAdmin) context.Context {
	return context.WithValue(ctx, adminContextKey{}, admin)
}

// GetAdminFromContext retrieves admin user from request context
func GetAdminFromContext(ctx context.Context) *AuthenticatedAdmin {
	admin, ok := ctx.Value(adminContextKey{}).(*AuthenticatedAdmin)
	if !ok {
		return nil
	}
	return admin
}

// GetRoleDisplayName returns a human-readable role name
func GetRoleDisplayName(role Role) string {
	switch role {
	case RoleSuperAdmin:
		return "Super Admin"
	case RoleAdmin:
		return "Admin"
	case RoleModerator:
		return "Moderator"
	case RoleViewer:
		return "Viewer"
	default:
		return string(role)
	}
}
