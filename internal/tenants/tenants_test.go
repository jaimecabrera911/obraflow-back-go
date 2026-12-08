package tenants

import (
	"context"
	"testing"

	"obraflow-back/internal/middleware"
)

type fakeTenantsRepo struct{}

func (f *fakeTenantsRepo) FindTenantWithRole(_ context.Context, tenantID, _ string) (*TenantResponse, error) {
	return &TenantResponse{ID: tenantID, Name: "ACME", Status: "active", Role: "owner"}, nil
}
func (f *fakeTenantsRepo) UpdateTenantName(_ context.Context, tenantID, _, name string) (*TenantResponse, error) {
	return &TenantResponse{ID: tenantID, Name: name, Status: "active", Role: "owner"}, nil
}

func TestTenantsService(t *testing.T) {
	svc := NewService(&fakeTenantsRepo{})
	ctx := middleware.AuthContext{TenantID: "t1", RoleID: "r1"}

	cur, err := svc.GetCurrentTenant(context.Background(), ctx)
	if err != nil || cur.Name != "ACME" {
		t.Fatalf("unexpected GetCurrentTenant: %+v err=%v", cur, err)
	}
	upd, err := svc.UpdateCurrentTenant(context.Background(), ctx, "ACME S.A.")
	if err != nil || upd.Name != "ACME S.A." {
		t.Fatalf("unexpected UpdateCurrentTenant: %+v err=%v", upd, err)
	}
}
