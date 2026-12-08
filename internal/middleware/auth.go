package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"obraflow-back/internal/crypto"
	"obraflow-back/internal/db"
	"obraflow-back/internal/httpx"
)

type ctxKey struct{}

// AuthContext holds the verified user, active tenant, session family, role, and permissions.
type AuthContext struct {
	UserID      string
	TenantID    string
	SessionID   string
	RoleID      string
	Permissions map[string]struct{}
}

// HasPermission reports whether the authenticated member holds permission key.
func (a AuthContext) HasPermission(key string) bool {
	_, ok := a.Permissions[key]
	return ok
}

// WithAuth attaches AuthContext to ctx.
func WithAuth(ctx context.Context, auth AuthContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, auth)
}

// AuthFromContext retrieves AuthContext from ctx.
func AuthFromContext(ctx context.Context) (AuthContext, bool) {
	auth, ok := ctx.Value(ctxKey{}).(AuthContext)
	return auth, ok
}

// MembershipSnapshot represents the live DB state of a user's membership in a tenant.
type MembershipSnapshot struct {
	RoleID          string
	TenantStatus    string
	EmailVerifiedAt *time.Time
	Permissions     []string
}

// SecurityStore abstracts the database checks used by auth/permission/platform-admin guards.
type SecurityStore interface {
	LoadMembership(ctx context.Context, userID, tenantID string) (*MembershipSnapshot, error)
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}

// PGSecurityStore implements SecurityStore against PostgreSQL.
type PGSecurityStore struct {
	DB db.DBTX
}

// LoadMembership queries active membership, tenant status, user verification, and role permissions.
func (s *PGSecurityStore) LoadMembership(ctx context.Context, userID, tenantID string) (*MembershipSnapshot, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT m.role_id, t.status, u.email_verified_at, rp.permission_key
		FROM memberships m
		INNER JOIN tenants t ON t.id = m.tenant_id
		INNER JOIN users u ON u.id = m.user_id
		LEFT JOIN role_permissions rp ON rp.role_id = m.role_id
		WHERE m.user_id = $1 AND m.tenant_id = $2
	`, userID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var snap *MembershipSnapshot
	for rows.Next() {
		var roleID, tenantStatus string
		var emailVerifiedAt *time.Time
		var permKey *string
		if err := rows.Scan(&roleID, &tenantStatus, &emailVerifiedAt, &permKey); err != nil {
			return nil, err
		}
		if snap == nil {
			snap = &MembershipSnapshot{
				RoleID:          roleID,
				TenantStatus:    tenantStatus,
				EmailVerifiedAt: emailVerifiedAt,
			}
		}
		if permKey != nil {
			snap.Permissions = append(snap.Permissions, *permKey)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return snap, nil
}

// IsPlatformAdmin reports whether userID has users.is_platform_admin = true.
func (s *PGSecurityStore) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	var isAdmin bool
	err := s.DB.QueryRow(ctx, `SELECT is_platform_admin FROM users WHERE id = $1`, userID).Scan(&isAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return isAdmin, nil
}

// Security provides HTTP middlewares for JWT authentication, RBAC permissions, and platform admin routes.
type Security struct {
	JWT     *crypto.JWTManager
	Store   SecurityStore
	NodeEnv string
}

func (s *Security) authenticate(r *http.Request) (AuthContext, error) {
	authHeader := r.Header.Get("Authorization")
	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 || parts[0] != "Bearer" || strings.TrimSpace(parts[1]) == "" {
		return AuthContext{}, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "Falta el access token")
	}

	claims, err := s.JWT.Verify(strings.TrimSpace(parts[1]))
	if err != nil {
		if errors.Is(err, crypto.ErrTokenExpired) {
			return AuthContext{}, httpx.NewError(http.StatusUnauthorized, "TOKEN_EXPIRED", "El access token ha caducado")
		}
		return AuthContext{}, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "El access token no es válido o caducó")
	}

	snap, err := s.Store.LoadMembership(r.Context(), claims.Subject, claims.TenantID)
	if err != nil {
		return AuthContext{}, err
	}
	if snap == nil {
		return AuthContext{}, httpx.NewError(http.StatusForbidden, "NOT_A_MEMBER", "No perteneces a este tenant")
	}
	if snap.EmailVerifiedAt == nil {
		return AuthContext{}, httpx.NewError(http.StatusForbidden, "EMAIL_NOT_VERIFIED", "Verifica tu email antes de entrar")
	}
	if snap.TenantStatus != "active" {
		return AuthContext{}, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	perms := make(map[string]struct{}, len(snap.Permissions))
	for _, p := range snap.Permissions {
		perms[p] = struct{}{}
	}

	return AuthContext{
		UserID:      claims.Subject,
		TenantID:    claims.TenantID,
		SessionID:   claims.SessionID,
		RoleID:      snap.RoleID,
		Permissions: perms,
	}, nil
}

// RequirePermissions requires valid JWT, active membership, and ALL specified permissions.
// With zero arguments, it requires an authenticated active tenant member without extra permissions.
func (s *Security) RequirePermissions(perms ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authCtx, err := s.authenticate(r)
			if err != nil {
				httpx.WriteError(w, err)
				return
			}
			for _, reqPerm := range perms {
				if !authCtx.HasPermission(reqPerm) {
					httpx.WriteError(w, s.forbiddenError(perms))
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(WithAuth(r.Context(), authCtx)))
		})
	}
}

// RequireAnyPermissions requires valid JWT, active membership, and AT LEAST ONE specified permission.
func (s *Security) RequireAnyPermissions(perms ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authCtx, err := s.authenticate(r)
			if err != nil {
				httpx.WriteError(w, err)
				return
			}
			if len(perms) > 0 {
				allowed := false
				for _, p := range perms {
					if authCtx.HasPermission(p) {
						allowed = true
						break
					}
				}
				if !allowed {
					httpx.WriteError(w, s.forbiddenError(perms))
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(WithAuth(r.Context(), authCtx)))
		})
	}
}

// RequirePlatformAdmin requires valid JWT, active membership, and users.is_platform_admin = true.
func (s *Security) RequirePlatformAdmin() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authCtx, err := s.authenticate(r)
			if err != nil {
				httpx.WriteError(w, err)
				return
			}
			isAdmin, err := s.Store.IsPlatformAdmin(r.Context(), authCtx.UserID)
			if err != nil {
				httpx.WriteError(w, err)
				return
			}
			if !isAdmin {
				httpx.WriteError(w, httpx.NewError(http.StatusForbidden, "FORBIDDEN", "Acceso exclusivo para administradores de plataforma"))
				return
			}
			next.ServeHTTP(w, r.WithContext(WithAuth(r.Context(), authCtx)))
		})
	}
}

func (s *Security) forbiddenError(required []string) *httpx.ApiError {
	if s.NodeEnv != "production" && len(required) > 0 {
		return httpx.NewError(http.StatusForbidden, "FORBIDDEN", "No tienes los permisos necesarios", map[string]any{
			"required": required,
		})
	}
	return httpx.NewError(http.StatusForbidden, "FORBIDDEN", "No tienes los permisos necesarios")
}
