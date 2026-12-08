package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"obraflow-back/internal/crypto"
)

type fakeSecurityStore struct {
	snap    *MembershipSnapshot
	isAdmin bool
}

func (f *fakeSecurityStore) LoadMembership(_ context.Context, _, _ string) (*MembershipSnapshot, error) {
	return f.snap, nil
}

func (f *fakeSecurityStore) IsPlatformAdmin(_ context.Context, _ string) (bool, error) {
	return f.isAdmin, nil
}

func TestSecurityMiddlewares(t *testing.T) {
	jwtMgr := crypto.NewJWTManager("12345678901234567890123456789012", 900)
	tok, _ := jwtMgr.Sign("u1", "t1", "s1")
	now := time.Now().UTC()

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	t.Run("rejects missing token with 401 TOKEN_INVALID", func(t *testing.T) {
		sec := &Security{JWT: jwtMgr, Store: &fakeSecurityStore{}, NodeEnv: "test"}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		sec.RequirePermissions("roles.view")(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("rejects suspended tenant with 403 TENANT_SUSPENDED", func(t *testing.T) {
		sec := &Security{
			JWT: jwtMgr,
			Store: &fakeSecurityStore{
				snap: &MembershipSnapshot{RoleID: "r1", TenantStatus: "suspended", EmailVerifiedAt: &now},
			},
			NodeEnv: "test",
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		sec.RequirePermissions("roles.view")(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if body["error"] != "TENANT_SUSPENDED" {
			t.Fatalf("expected TENANT_SUSPENDED, got %v", body["error"])
		}
	})

	t.Run("rejects missing permission with 403 FORBIDDEN", func(t *testing.T) {
		sec := &Security{
			JWT: jwtMgr,
			Store: &fakeSecurityStore{
				snap: &MembershipSnapshot{RoleID: "r1", TenantStatus: "active", EmailVerifiedAt: &now, Permissions: []string{"tenant.view"}},
			},
			NodeEnv: "test",
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		sec.RequirePermissions("roles.manage")(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	t.Run("allows RequireAnyPermissions when one matches", func(t *testing.T) {
		sec := &Security{
			JWT: jwtMgr,
			Store: &fakeSecurityStore{
				snap: &MembershipSnapshot{RoleID: "r1", TenantStatus: "active", EmailVerifiedAt: &now, Permissions: []string{"roles.view"}},
			},
			NodeEnv: "test",
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		sec.RequireAnyPermissions("roles.view", "roles.manage")(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("RequirePlatformAdmin checks flag", func(t *testing.T) {
		sec := &Security{
			JWT: jwtMgr,
			Store: &fakeSecurityStore{
				snap:    &MembershipSnapshot{RoleID: "r1", TenantStatus: "active", EmailVerifiedAt: &now},
				isAdmin: false,
			},
			NodeEnv: "test",
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		sec.RequirePlatformAdmin()(okHandler).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})
}
