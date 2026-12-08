package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/middleware"
)

type noopMailer struct{}

func (n *noopMailer) Send(_ context.Context, _ mail.Message) error { return nil }

type fakePlatformRepo struct {
	tenant    *PlatformTenantDetail
	isMember  bool
	suspended bool
}

func (f *fakePlatformRepo) FindTenants(_ context.Context, _ ListTenantsQuery) (*ListTenantsResponse, error) {
	return nil, nil
}
func (f *fakePlatformRepo) FindTenantByID(_ context.Context, _ string) (*PlatformTenantDetail, error) {
	return f.tenant, nil
}
func (f *fakePlatformRepo) IsMemberOfTenant(_ context.Context, _, _ string) (bool, error) {
	return f.isMember, nil
}
func (f *fakePlatformRepo) CreateTenantWithSystemRolesAndInvitation(_ context.Context, name, ownerEmail, _, _ string, expiresAt time.Time) (*CreatePlatformTenantResponse, error) {
	return &CreatePlatformTenantResponse{
		Tenant:     CreatedTenantSummary{ID: "t1", Name: name, Status: "active"},
		Invitation: CreatedInvitationSummary{ID: "i1", Email: ownerEmail, ExpiresAt: expiresAt},
	}, nil
}
func (f *fakePlatformRepo) SuspendTenant(_ context.Context, id string) (*PlatformTenantDetail, error) {
	f.suspended = true
	return &PlatformTenantDetail{ID: id, Status: "suspended"}, nil
}
func (f *fakePlatformRepo) ReactivateTenant(_ context.Context, id string) (*PlatformTenantDetail, error) {
	return &PlatformTenantDetail{ID: id, Status: "active"}, nil
}

func TestPlatformService(t *testing.T) {
	authCtx := middleware.AuthContext{UserID: "u-admin"}
	var apiErr *httpx.ApiError

	svcSelf := NewService(&fakePlatformRepo{
		tenant:   &PlatformTenantDetail{ID: "t1", Status: "active"},
		isMember: true,
	}, &noopMailer{}, "http://localhost:3000", nil)
	_, err := svcSelf.SuspendTenant(context.Background(), authCtx, "t1")
	if !errors.As(err, &apiErr) || apiErr.Code != "SELF_TENANT_SUSPEND" {
		t.Fatalf("expected SELF_TENANT_SUSPEND, got %v", err)
	}

	repoIdem := &fakePlatformRepo{tenant: &PlatformTenantDetail{ID: "t2", Status: "suspended"}}
	svcIdem := NewService(repoIdem, &noopMailer{}, "http://localhost:3000", nil)
	res, err := svcIdem.SuspendTenant(context.Background(), authCtx, "t2")
	if err != nil || res.Status != "suspended" || repoIdem.suspended {
		t.Fatalf("expected idempotent suspend, res=%+v err=%v", res, err)
	}
}
