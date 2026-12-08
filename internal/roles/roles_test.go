package roles

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"obraflow-back/internal/httpx"
)

type fakeRolesRepo struct {
	role        *RoleRow
	memberCount int
	deleted     bool
}

func (f *fakeRolesRepo) FindRolesWithDetails(_ context.Context, _ string) ([]RoleDetail, error) {
	return nil, nil
}
func (f *fakeRolesRepo) FindRoleByID(_ context.Context, _, _ string) (*RoleRow, error) {
	return f.role, nil
}
func (f *fakeRolesRepo) CreateRole(_ context.Context, _ string, input RoleInput) (*RoleItem, error) {
	return &RoleItem{ID: "r1", Name: input.Name, Description: input.Description, Permissions: input.Permissions}, nil
}
func (f *fakeRolesRepo) UpdateRole(_ context.Context, id, _ string, input RoleInput) (*RoleItem, error) {
	return &RoleItem{ID: id, Name: input.Name, Description: input.Description, Permissions: input.Permissions}, nil
}
func (f *fakeRolesRepo) CountMembersWithRole(_ context.Context, _, _ string) (int, error) {
	return f.memberCount, nil
}
func (f *fakeRolesRepo) DeleteRole(_ context.Context, _, _ string) error {
	f.deleted = true
	return nil
}

func TestRolesService(t *testing.T) {
	t.Run("permissions catalog includes all 6 groups and 20 permissions", func(t *testing.T) {
		svc := NewService(&fakeRolesRepo{})
		catalog := svc.GetPermissionsCatalog()
		if len(catalog) != 6 {
			t.Fatalf("expected 6 groups, got %d", len(catalog))
		}
		total := 0
		for _, g := range catalog {
			total += len(g.Permissions)
		}
		if total != 20 {
			t.Fatalf("expected 20 permissions, got %d", total)
		}
	})

	t.Run("updateRole blocks system role and self role edit", func(t *testing.T) {
		input := RoleInput{Name: "X", Permissions: []string{"tenant.view"}}
		svcSys := NewService(&fakeRolesRepo{role: &RoleRow{ID: "r1", IsSystem: true}})
		_, err := svcSys.UpdateRole(context.Background(), "t1", "r2", "r1", input)
		var apiErr *httpx.ApiError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
			t.Fatalf("expected 403, got %v", err)
		}

		svcSelf := NewService(&fakeRolesRepo{role: &RoleRow{ID: "r1", IsSystem: false}})
		_, err = svcSelf.UpdateRole(context.Background(), "t1", "r1", "r1", input)
		if !errors.As(err, &apiErr) || apiErr.Code != "SELF_ROLE_EDIT" {
			t.Fatalf("expected SELF_ROLE_EDIT, got %v", err)
		}
	})

	t.Run("deleteRole blocks role in use", func(t *testing.T) {
		svc := NewService(&fakeRolesRepo{role: &RoleRow{ID: "r1", IsSystem: false}, memberCount: 2})
		err := svc.DeleteRole(context.Background(), "t1", "r1")
		var apiErr *httpx.ApiError
		if !errors.As(err, &apiErr) || apiErr.Code != "ROLE_IN_USE" {
			t.Fatalf("expected ROLE_IN_USE, got %v", err)
		}

		repo := &fakeRolesRepo{role: &RoleRow{ID: "r1", IsSystem: false}, memberCount: 0}
		svcOK := NewService(repo)
		if err := svcOK.DeleteRole(context.Background(), "t1", "r1"); err != nil || !repo.deleted {
			t.Fatalf("expected delete success, err=%v deleted=%v", err, repo.deleted)
		}
	})
}
