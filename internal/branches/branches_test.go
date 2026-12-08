package branches

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"obraflow-back/internal/httpx"
)

type fakeBranchesRepo struct {
	branch *Branch
	byCode *Branch
	refs   int
}

func (f *fakeBranchesRepo) ListBranches(_ context.Context, _ string, _ ListBranchesQuery) (*ListBranchesResult, error) {
	return nil, nil
}
func (f *fakeBranchesRepo) FindBranchByID(_ context.Context, _, _ string) (*Branch, error) {
	return f.branch, nil
}
func (f *fakeBranchesRepo) FindBranchByCode(_ context.Context, _, _ string) (*Branch, error) {
	return f.byCode, nil
}
func (f *fakeBranchesRepo) CreateBranch(_ context.Context, tenantID string, input CreateBranchInput) (*Branch, error) {
	return &Branch{ID: "b1", TenantID: tenantID, Name: input.Name, Code: input.Code, Status: "active"}, nil
}
func (f *fakeBranchesRepo) UpdateBranch(_ context.Context, id, tenantID string, _ UpdateBranchInput) (*Branch, error) {
	return &Branch{ID: id, TenantID: tenantID}, nil
}
func (f *fakeBranchesRepo) SetDefaultBranch(_ context.Context, id, tenantID string) (*Branch, error) {
	return &Branch{ID: id, TenantID: tenantID, IsDefault: true}, nil
}
func (f *fakeBranchesRepo) DeleteBranch(_ context.Context, _, _ string) error { return nil }
func (f *fakeBranchesRepo) CountReferences(_ context.Context, _, _ string) (int, error) {
	return f.refs, nil
}

func TestBranchesService(t *testing.T) {
	var apiErr *httpx.ApiError

	t.Run("rejects duplicate code on create", func(t *testing.T) {
		svc := NewService(&fakeBranchesRepo{byCode: &Branch{ID: "b0"}})
		_, err := svc.CreateBranch(context.Background(), "t1", CreateBranchInput{Name: "Norte", Code: "NORTE"})
		if !errors.As(err, &apiErr) || apiErr.Code != "BRANCH_CODE_ALREADY_EXISTS" {
			t.Fatalf("expected BRANCH_CODE_ALREADY_EXISTS, got %v", err)
		}
	})

	t.Run("cannot deactivate or delete default branch", func(t *testing.T) {
		inactive := "inactive"
		svc := NewService(&fakeBranchesRepo{branch: &Branch{ID: "b1", IsDefault: true, Status: "active"}})
		_, err := svc.UpdateBranch(context.Background(), "t1", "b1", UpdateBranchInput{Status: &inactive})
		if !errors.As(err, &apiErr) || apiErr.Code != "CANNOT_DEACTIVATE_DEFAULT_BRANCH" {
			t.Fatalf("expected CANNOT_DEACTIVATE_DEFAULT_BRANCH, got %v", err)
		}

		err = svc.DeleteBranch(context.Background(), "t1", "b1")
		if !errors.As(err, &apiErr) || apiErr.Code != "CANNOT_DELETE_DEFAULT_BRANCH" {
			t.Fatalf("expected CANNOT_DELETE_DEFAULT_BRANCH, got %v", err)
		}
	})

	t.Run("cannot set inactive branch as default", func(t *testing.T) {
		svc := NewService(&fakeBranchesRepo{branch: &Branch{ID: "b1", Status: "inactive"}})
		_, err := svc.SetDefaultBranch(context.Background(), "t1", "b1")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != "BRANCH_INACTIVE" {
			t.Fatalf("expected 400 BRANCH_INACTIVE, got %v", err)
		}
	})

	t.Run("cannot delete branch in use", func(t *testing.T) {
		svc := NewService(&fakeBranchesRepo{branch: &Branch{ID: "b2", IsDefault: false}, refs: 3})
		err := svc.DeleteBranch(context.Background(), "t1", "b2")
		if !errors.As(err, &apiErr) || apiErr.Code != "BRANCH_IN_USE" {
			t.Fatalf("expected BRANCH_IN_USE, got %v", err)
		}
	})
}
