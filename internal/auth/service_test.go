package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"obraflow-back/internal/crypto"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/middleware"
)

type noopMailer struct {
	sent []mail.Message
}

func (m *noopMailer) Send(_ context.Context, msg mail.Message) error {
	m.sent = append(m.sent, msg)
	return nil
}

type fakeAuthRepo struct {
	user         *UserAuthRecord
	memberships  []MembershipInfo
	permissions  []string
	failedLogged bool
	rotateResult RotateRefreshResult
	switchedTo   string
}

func (f *fakeAuthRepo) Register(_ context.Context, _ RegisterRecord) (string, string, error) {
	return "u1", "t1", nil
}
func (f *fakeAuthRepo) VerifyEmail(_ context.Context, _ string) error { return nil }
func (f *fakeAuthRepo) ReplaceVerificationToken(_ context.Context, _ ResendRecord) (*MailRecipient, error) {
	return nil, nil
}
func (f *fakeAuthRepo) FindUserByID(_ context.Context, _ string) (*UserProfileRecord, error) {
	return &UserProfileRecord{ID: "u1", Name: "Ana", Email: "ana@acme.com"}, nil
}
func (f *fakeAuthRepo) FindByEmail(_ context.Context, _ string) (*UserAuthRecord, error) {
	return f.user, nil
}
func (f *fakeAuthRepo) MembershipsOf(_ context.Context, _ string) ([]MembershipInfo, error) {
	return f.memberships, nil
}
func (f *fakeAuthRepo) PermissionsOf(_ context.Context, _ string) ([]string, error) {
	return f.permissions, nil
}
func (f *fakeAuthRepo) RecordFailedLogin(_ context.Context, _ string) error {
	f.failedLogged = true
	return nil
}
func (f *fakeAuthRepo) RecordSuccessfulLogin(_ context.Context, _, _ string) error  { return nil }
func (f *fakeAuthRepo) CreateRefreshToken(_ context.Context, _ RefreshRecord) error { return nil }
func (f *fakeAuthRepo) RotateRefreshToken(_ context.Context, _, _ string, _ time.Time) (RotateRefreshResult, error) {
	return f.rotateResult, nil
}
func (f *fakeAuthRepo) RevokeFamilyByTokenHash(_ context.Context, _ string) error { return nil }
func (f *fakeAuthRepo) SwitchTenant(_ context.Context, _, _, _, targetTenantID, _ string, _ time.Time) error {
	f.switchedTo = targetTenantID
	return nil
}
func (f *fakeAuthRepo) CreatePasswordResetToken(_ context.Context, _, _ string, _ time.Time) (*MailRecipient, error) {
	return nil, nil
}
func (f *fakeAuthRepo) ResetPassword(_ context.Context, _, _ string, _ func(string) (bool, error)) error {
	return nil
}
func (f *fakeAuthRepo) UpdateProfile(_ context.Context, userID, name string) (*UserProfileRecord, error) {
	return &UserProfileRecord{ID: userID, Name: name, Email: "ana@acme.com"}, nil
}
func (f *fakeAuthRepo) ChangePassword(_ context.Context, _, _, _ string, _, _ func(string) (bool, error)) error {
	return nil
}

func assertApiErr(t *testing.T, err error, status int, code string) {
	t.Helper()
	var apiErr *httpx.ApiError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *httpx.ApiError, got %v", err)
	}
	if apiErr.Status != status || apiErr.Code != code {
		t.Fatalf("expected %d %s, got %d %s", status, code, apiErr.Status, apiErr.Code)
	}
}

func TestPickActiveTenant(t *testing.T) {
	t1 := "t1"
	t2 := "t2"
	list := []MembershipInfo{
		{TenantID: "t1", TenantStatus: "active"},
		{TenantID: "t2", TenantStatus: "suspended"},
	}
	got, ok := PickActiveTenant(&t2, list)
	if !ok || got.TenantID != "t1" {
		t.Fatalf("expected fallback to active t1 when lastTenant is suspended, got %+v", got)
	}
	got, ok = PickActiveTenant(&t1, list)
	if !ok || got.TenantID != "t1" {
		t.Fatalf("expected t1, got %+v", got)
	}
}

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("password", "short") == nil {
		t.Fatal("expected short password error")
	}
	if ValidatePassword("password", "123456789012") == nil {
		t.Fatal("expected common password error")
	}
	if ValidatePassword("password", "obraflow-2026-segura") != nil {
		t.Fatal("expected valid password")
	}
}

func TestAuthServiceLoginAndRefresh(t *testing.T) {
	jwtMgr := crypto.NewJWTManager("12345678901234567890123456789012", 900)
	pwHash, _ := crypto.HashPassword("obraflow-2026-segura")
	now := time.Now().UTC()
	future := now.Add(10 * time.Minute)

	t.Run("locked account returns 423 ACCOUNT_LOCKED", func(t *testing.T) {
		svc := NewService(&fakeAuthRepo{
			user: &UserAuthRecord{ID: "u1", LockedUntil: &future},
		}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err := svc.Login(context.Background(), "ana@acme.com", "any")
		assertApiErr(t, err, http.StatusLocked, "ACCOUNT_LOCKED")
	})

	t.Run("unverified email returns 403 EMAIL_NOT_VERIFIED", func(t *testing.T) {
		svc := NewService(&fakeAuthRepo{
			user: &UserAuthRecord{ID: "u1", PasswordHash: pwHash},
		}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err := svc.Login(context.Background(), "ana@acme.com", "obraflow-2026-segura")
		assertApiErr(t, err, http.StatusForbidden, "EMAIL_NOT_VERIFIED")
	})

	t.Run("wrong password logs failure and returns 401 INVALID_CREDENTIALS", func(t *testing.T) {
		repo := &fakeAuthRepo{
			user: &UserAuthRecord{ID: "u1", PasswordHash: pwHash, EmailVerifiedAt: &now},
		}
		svc := NewService(repo, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err := svc.Login(context.Background(), "ana@acme.com", "wrong-password-123")
		assertApiErr(t, err, http.StatusUnauthorized, "INVALID_CREDENTIALS")
		if !repo.failedLogged {
			t.Fatal("expected failed login to be recorded")
		}
	})

	t.Run("successful login returns session", func(t *testing.T) {
		repo := &fakeAuthRepo{
			user:        &UserAuthRecord{ID: "u1", PasswordHash: pwHash, EmailVerifiedAt: &now},
			memberships: []MembershipInfo{{TenantID: "t1", TenantName: "ACME", TenantStatus: "active", RoleID: "r1", RoleName: "owner"}},
			permissions: []string{"tenant.view"},
		}
		svc := NewService(repo, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		sess, err := svc.Login(context.Background(), "ana@acme.com", "obraflow-2026-segura")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sess.AccessToken == "" || sess.RefreshToken == "" || sess.ActiveTenant.ID != "t1" {
			t.Fatalf("unexpected session: %+v", sess)
		}
	})

	t.Run("refresh handles invalid/expired/not_member/suspended", func(t *testing.T) {
		cases := []struct {
			repoStatus string
			httpStatus int
			code       string
		}{
			{"invalid", http.StatusUnauthorized, "TOKEN_INVALID"},
			{"expired", http.StatusUnauthorized, "TOKEN_EXPIRED"},
			{"not_member", http.StatusForbidden, "NOT_A_MEMBER"},
			{"tenant_suspended", http.StatusForbidden, "TENANT_SUSPENDED"},
		}
		for _, tc := range cases {
			svc := NewService(&fakeAuthRepo{rotateResult: RotateRefreshResult{Status: tc.repoStatus}}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
			_, err := svc.Refresh(context.Background(), "tok")
			assertApiErr(t, err, tc.httpStatus, tc.code)
		}
	})

	t.Run("switchTenant rejects non-member and switches valid tenant", func(t *testing.T) {
		repo := &fakeAuthRepo{
			memberships: []MembershipInfo{{TenantID: "t2", TenantName: "Beta", TenantStatus: "active", RoleID: "r2", RoleName: "admin"}},
		}
		svc := NewService(repo, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err := svc.SwitchTenant(context.Background(), middleware.AuthContext{UserID: "u1", SessionID: "s1"}, "t-other")
		assertApiErr(t, err, http.StatusForbidden, "NOT_A_MEMBER")

		sess, err := svc.SwitchTenant(context.Background(), middleware.AuthContext{UserID: "u1", SessionID: "s1"}, "t2")
		if err != nil || sess.ActiveTenant.ID != "t2" || repo.switchedTo != "t2" {
			t.Fatalf("unexpected switchTenant result: sess=%+v err=%v", sess, err)
		}
	})
}
