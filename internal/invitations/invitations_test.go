package invitations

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

type noopMailer struct{}

func (n *noopMailer) Send(_ context.Context, _ mail.Message) error { return nil }

type fakeInvRepo struct {
	role       *RoleRef
	isMember   bool
	hasPending bool
	acceptRes  *AcceptRepoResult
}

func (f *fakeInvRepo) FindRoleInTenant(_ context.Context, _, _ string) (*RoleRef, error) {
	return f.role, nil
}
func (f *fakeInvRepo) FindTenant(_ context.Context, _ string) (string, bool, error) {
	return "ACME", true, nil
}
func (f *fakeInvRepo) IsMemberOfTenant(_ context.Context, _, _ string) (bool, error) {
	return f.isMember, nil
}
func (f *fakeInvRepo) HasActivePendingInvitation(_ context.Context, _, _ string) (bool, error) {
	return f.hasPending, nil
}
func (f *fakeInvRepo) CreateInvitation(_ context.Context, _, email, roleID, _, _ string, expiresAt time.Time) (*InvitationResponse, error) {
	return &InvitationResponse{ID: "inv1", Email: email, RoleID: roleID, ExpiresAt: expiresAt}, nil
}
func (f *fakeInvRepo) ListPendingInvitations(_ context.Context, _ string) ([]PendingInvitationItem, error) {
	return nil, nil
}
func (f *fakeInvRepo) DeleteInvitation(_ context.Context, _, _ string) (bool, error) {
	return true, nil
}
func (f *fakeInvRepo) AcceptInvitation(_ context.Context, _ string, _, _ *string) (*AcceptRepoResult, error) {
	return f.acceptRes, nil
}

func TestInvitationsService(t *testing.T) {
	jwtMgr := crypto.NewJWTManager("12345678901234567890123456789012", 900)
	authCtx := middleware.AuthContext{UserID: "u1", TenantID: "t1"}
	var apiErr *httpx.ApiError

	t.Run("rejects owner role and existing member and duplicate pending", func(t *testing.T) {
		svcOwner := NewService(&fakeInvRepo{role: &RoleRef{ID: "r0", Name: "owner"}}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err := svcOwner.CreateInvitation(context.Background(), authCtx, "a@b.com", "r0")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("expected 400 for owner role, got %v", err)
		}

		svcMem := NewService(&fakeInvRepo{role: &RoleRef{ID: "r1", Name: "admin"}, isMember: true}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err = svcMem.CreateInvitation(context.Background(), authCtx, "a@b.com", "r1")
		if !errors.As(err, &apiErr) || apiErr.Code != "ALREADY_MEMBER" {
			t.Fatalf("expected ALREADY_MEMBER, got %v", err)
		}

		svcPend := NewService(&fakeInvRepo{role: &RoleRef{ID: "r1", Name: "admin"}, hasPending: true}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		_, err = svcPend.CreateInvitation(context.Background(), authCtx, "a@b.com", "r1")
		if !errors.As(err, &apiErr) || apiErr.Code != "INVITATION_PENDING" {
			t.Fatalf("expected INVITATION_PENDING, got %v", err)
		}
	})

	t.Run("acceptInvitation returns created session or existing tenant", func(t *testing.T) {
		svcCreated := NewService(&fakeInvRepo{
			acceptRes: &AcceptRepoResult{
				Branch:       "created",
				UserID:       "u2",
				TenantID:     "t1",
				TenantName:   "ACME",
				RoleID:       "r1",
				RoleName:     "admin",
				Permissions:  []string{"tenant.view"},
				FamilyID:     "f1",
				RefreshToken: "rt1",
			},
		}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		res, err := svcCreated.AcceptInvitation(context.Background(), "tok", nil, nil)
		if err != nil || res.Status != "created" || res.Session.AccessToken == "" {
			t.Fatalf("expected created session, got res=%+v err=%v", res, err)
		}

		svcExisting := NewService(&fakeInvRepo{
			acceptRes: &AcceptRepoResult{Branch: "existing", TenantID: "t1", TenantName: "ACME"},
		}, &noopMailer{}, jwtMgr, "http://localhost:3000", 900, nil)
		res2, err := svcExisting.AcceptInvitation(context.Background(), "tok", nil, nil)
		if err != nil || res2.Status != "existing" || res2.Tenant.TenantID != "t1" {
			t.Fatalf("expected existing tenant, got res=%+v err=%v", res2, err)
		}
	})
}
