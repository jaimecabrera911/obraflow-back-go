package members

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

type fakeMembersRepo struct {
	member  *MemberDetail
	role    *RoleRef
	deleted bool
}

func (f *fakeMembersRepo) FindMembers(_ context.Context, _ string, _ ListMembersQuery) (*ListMembersResult, error) {
	return nil, nil
}
func (f *fakeMembersRepo) FindMember(_ context.Context, _, _ string) (*MemberDetail, error) {
	return f.member, nil
}
func (f *fakeMembersRepo) FindRole(_ context.Context, _, _ string) (*RoleRef, error) {
	return f.role, nil
}
func (f *fakeMembersRepo) UpdateMemberRole(_ context.Context, _, userID, newRoleID string) (*MemberItem, error) {
	return &MemberItem{UserID: userID, Role: RoleRef{ID: newRoleID, Name: f.role.Name}}, nil
}
func (f *fakeMembersRepo) DeleteMember(_ context.Context, _, _ string) error {
	f.deleted = true
	return nil
}

func TestMembersService(t *testing.T) {
	authCtx := middleware.AuthContext{
		UserID:      "u-self",
		TenantID:    "t1",
		Permissions: map[string]struct{}{"members.update_role": {}},
	}

	t.Run("cannot change own role or owner role or assign owner", func(t *testing.T) {
		var apiErr *httpx.ApiError

		svcSelf := NewService(&fakeMembersRepo{member: &MemberDetail{UserID: "u-self", RoleName: "admin"}})
		_, err := svcSelf.UpdateRole(context.Background(), authCtx, "u-self", "r2")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict {
			t.Fatalf("expected 409 for self role change, got %v", err)
		}

		svcOwner := NewService(&fakeMembersRepo{member: &MemberDetail{UserID: "u2", RoleName: "owner"}})
		_, err = svcOwner.UpdateRole(context.Background(), authCtx, "u2", "r2")
		if !errors.As(err, &apiErr) || apiErr.Code != "LAST_OWNER" {
			t.Fatalf("expected LAST_OWNER, got %v", err)
		}

		svcTargetOwner := NewService(&fakeMembersRepo{
			member: &MemberDetail{UserID: "u2", RoleName: "member"},
			role:   &RoleRef{ID: "r-own", Name: "owner"},
		})
		_, err = svcTargetOwner.UpdateRole(context.Background(), authCtx, "u2", "r-own")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("expected 400 when assigning owner, got %v", err)
		}
	})

	t.Run("deleteMember enforces permission for others and allows self leave", func(t *testing.T) {
		var apiErr *httpx.ApiError

		svc := NewService(&fakeMembersRepo{member: &MemberDetail{UserID: "u2", RoleName: "member"}})
		err := svc.DeleteMember(context.Background(), authCtx, "u2")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
			t.Fatalf("expected 403 without members.remove, got %v", err)
		}

		repoSelf := &fakeMembersRepo{member: &MemberDetail{UserID: "u-self", RoleName: "member"}}
		svcSelf := NewService(repoSelf)
		if err := svcSelf.DeleteMember(context.Background(), authCtx, "u-self"); err != nil || !repoSelf.deleted {
			t.Fatalf("expected self leave to succeed, err=%v", err)
		}
	})
}
