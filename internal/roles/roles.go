package roles

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/auth"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

type PermissionCatalogItem struct {
	Key         string `json:"key"`
	Description string `json:"description"`
}

type PermissionGroup struct {
	Group       string                  `json:"group"`
	Permissions []PermissionCatalogItem `json:"permissions"`
}

type RoleDetail struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	IsSystem    bool     `json:"isSystem"`
	MemberCount int      `json:"memberCount"`
	Permissions []string `json:"permissions"`
}

type RoleItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	IsSystem    bool     `json:"isSystem"`
	Permissions []string `json:"permissions"`
}

type RoleRow struct {
	ID          string
	Name        string
	Description *string
	IsSystem    bool
	TenantID    string
}

type RoleInput struct {
	Name        string
	Description *string
	Permissions []string
}

type Repository interface {
	FindRolesWithDetails(ctx context.Context, tenantID string) ([]RoleDetail, error)
	FindRoleByID(ctx context.Context, id, tenantID string) (*RoleRow, error)
	CreateRole(ctx context.Context, tenantID string, input RoleInput) (*RoleItem, error)
	UpdateRole(ctx context.Context, id, tenantID string, input RoleInput) (*RoleItem, error)
	CountMembersWithRole(ctx context.Context, roleID, tenantID string) (int, error)
	DeleteRole(ctx context.Context, id, tenantID string) error
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindRolesWithDetails(ctx context.Context, tenantID string) ([]RoleDetail, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT ro.id, ro.name, ro.description, ro.is_system, count(DISTINCT m.id)::int
		FROM roles ro
		LEFT JOIN memberships m ON m.role_id = ro.id AND m.tenant_id = ro.tenant_id
		WHERE ro.tenant_id = $1
		GROUP BY ro.id
		ORDER BY CASE ro.name WHEN 'owner' THEN 1 WHEN 'admin' THEN 2 WHEN 'member' THEN 3 ELSE 4 END, ro.name
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	details := make([]RoleDetail, 0)
	var roleIDs []string
	for rows.Next() {
		var d RoleDetail
		if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.IsSystem, &d.MemberCount); err != nil {
			return nil, err
		}
		d.Permissions = make([]string, 0)
		details = append(details, d)
		roleIDs = append(roleIDs, d.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(details) == 0 {
		return details, nil
	}

	permRows, err := r.pool.Query(ctx, `
		SELECT role_id, permission_key FROM role_permissions WHERE role_id = ANY($1::uuid[])
	`, roleIDs)
	if err != nil {
		return nil, err
	}
	defer permRows.Close()

	permsByRole := make(map[string][]string)
	for permRows.Next() {
		var rid, pkey string
		if err := permRows.Scan(&rid, &pkey); err != nil {
			return nil, err
		}
		permsByRole[rid] = append(permsByRole[rid], pkey)
	}
	if err := permRows.Err(); err != nil {
		return nil, err
	}

	for i := range details {
		if perms, ok := permsByRole[details[i].ID]; ok {
			details[i].Permissions = perms
		}
	}
	return details, nil
}

func (r *PGRepository) FindRoleByID(ctx context.Context, id, tenantID string) (*RoleRow, error) {
	var row RoleRow
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, description, is_system, tenant_id
		FROM roles WHERE id = $1 AND tenant_id = $2
	`, id, tenantID).Scan(&row.ID, &row.Name, &row.Description, &row.IsSystem, &row.TenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *PGRepository) CreateRole(ctx context.Context, tenantID string, input RoleInput) (*RoleItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var item RoleItem
	err = tx.QueryRow(ctx, `
		INSERT INTO roles (tenant_id, name, description, is_system)
		VALUES ($1, $2, $3, false)
		RETURNING id, name, description, is_system
	`, tenantID, input.Name, input.Description).Scan(&item.ID, &item.Name, &item.Description, &item.IsSystem)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "Ya existe un rol con ese nombre")
		}
		return nil, err
	}

	if len(input.Permissions) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO role_permissions (role_id, permission_key)
			SELECT $1, unnest($2::text[])
		`, item.ID, input.Permissions); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	item.Permissions = append([]string(nil), input.Permissions...)
	return &item, nil
}

func (r *PGRepository) UpdateRole(ctx context.Context, id, tenantID string, input RoleInput) (*RoleItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var item RoleItem
	err = tx.QueryRow(ctx, `
		UPDATE roles SET name = $1, description = $2, updated_at = $3
		WHERE id = $4 AND tenant_id = $5
		RETURNING id, name, description, is_system
	`, input.Name, input.Description, time.Now().UTC(), id, tenantID).
		Scan(&item.ID, &item.Name, &item.Description, &item.IsSystem)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "Ya existe un rol con ese nombre")
		}
		return nil, err
	}

	if _, err := tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1`, id); err != nil {
		return nil, err
	}
	if len(input.Permissions) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO role_permissions (role_id, permission_key)
			SELECT $1, unnest($2::text[])
		`, id, input.Permissions); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	item.Permissions = append([]string(nil), input.Permissions...)
	return &item, nil
}

func (r *PGRepository) CountMembersWithRole(ctx context.Context, roleID, tenantID string) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM memberships WHERE role_id = $1 AND tenant_id = $2
	`, roleID, tenantID).Scan(&count)
	return count, err
}

func (r *PGRepository) DeleteRole(ctx context.Context, id, tenantID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM roles WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	return err
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) GetPermissionsCatalog() []PermissionGroup {
	groupsOrder := []string{"tenant", "members", "roles", "branches", "crm", "projects"}
	grouped := make(map[string][]PermissionCatalogItem, len(groupsOrder))
	for _, g := range groupsOrder {
		grouped[g] = make([]PermissionCatalogItem, 0)
	}
	for _, p := range auth.PermissionsCatalog {
		grouped[p.Group] = append(grouped[p.Group], PermissionCatalogItem{
			Key:         p.Key,
			Description: p.Description,
		})
	}
	res := make([]PermissionGroup, 0, len(groupsOrder))
	for _, g := range groupsOrder {
		res = append(res, PermissionGroup{
			Group:       g,
			Permissions: grouped[g],
		})
	}
	return res
}

func (s *Service) GetRoles(ctx context.Context, tenantID string) ([]RoleDetail, error) {
	return s.repo.FindRolesWithDetails(ctx, tenantID)
}

func (s *Service) CreateRole(ctx context.Context, tenantID string, input RoleInput) (*RoleItem, error) {
	return s.repo.CreateRole(ctx, tenantID, input)
}

func (s *Service) UpdateRole(ctx context.Context, tenantID, userRoleID, roleID string, input RoleInput) (*RoleItem, error) {
	role, err := s.repo.FindRoleByID(ctx, roleID, tenantID)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El rol no existe")
	}
	if role.IsSystem {
		return nil, httpx.NewError(http.StatusForbidden, "FORBIDDEN", "No se pueden editar roles de sistema")
	}
	if role.ID == userRoleID {
		return nil, httpx.NewError(http.StatusConflict, "SELF_ROLE_EDIT", "No puedes editar tu propio rol")
	}
	return s.repo.UpdateRole(ctx, roleID, tenantID, input)
}

func (s *Service) DeleteRole(ctx context.Context, tenantID, roleID string) error {
	role, err := s.repo.FindRoleByID(ctx, roleID, tenantID)
	if err != nil {
		return err
	}
	if role == nil {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El rol no existe")
	}
	if role.IsSystem {
		return httpx.NewError(http.StatusForbidden, "FORBIDDEN", "No se pueden borrar roles de sistema")
	}
	memberCount, err := s.repo.CountMembersWithRole(ctx, roleID, tenantID)
	if err != nil {
		return err
	}
	if memberCount > 0 {
		return httpx.NewError(http.StatusConflict, "ROLE_IN_USE", "El rol está asignado a miembros y no se puede borrar")
	}
	return s.repo.DeleteRole(ctx, roleID, tenantID)
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequireAnyPermissions("roles.view", "roles.manage")).Get("/permissions", h.getPermissions)
	r.With(sec.RequireAnyPermissions("roles.view", "roles.manage")).Get("/roles", h.getRoles)
	r.With(sec.RequirePermissions("roles.manage")).Post("/roles", h.createRole)
	r.With(sec.RequirePermissions("roles.manage")).Patch("/roles/{id}", h.updateRole)
	r.With(sec.RequirePermissions("roles.manage")).Delete("/roles/{id}", h.deleteRole)
}

func (h *Handler) getPermissions(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": h.service.GetPermissionsCatalog()})
}

func (h *Handler) getRoles(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	list, err := h.service.GetRoles(r.Context(), authCtx.TenantID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
}

func parseRoleBody(r *http.Request) (RoleInput, error) {
	var body struct {
		Name        string                 `json:"name"`
		Description httpx.Optional[string] `json:"description"`
		Permissions []string               `json:"permissions"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		return RoleInput{}, err
	}

	var issues []httpx.ValidationIssue
	name := strings.TrimSpace(body.Name)
	nameLen := utf8.RuneCountInString(name)
	if nameLen < 2 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"})
	} else if nameLen > 50 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre no puede superar 50 caracteres"})
	}

	var desc *string
	if body.Description.Set && body.Description.Value != nil {
		d := strings.TrimSpace(*body.Description.Value)
		if utf8.RuneCountInString(d) > 200 {
			issues = append(issues, httpx.ValidationIssue{Path: "description", Message: "La descripción no puede superar 200 caracteres"})
		} else {
			desc = &d
		}
	}

	if len(body.Permissions) == 0 {
		issues = append(issues, httpx.ValidationIssue{Path: "permissions", Message: "Debe incluir al menos un permiso"})
	} else {
		seen := make(map[string]struct{}, len(body.Permissions))
		dup := false
		for _, p := range body.Permissions {
			if !auth.IsValidPermission(p) {
				issues = append(issues, httpx.ValidationIssue{Path: "permissions", Message: "Permiso desconocido: " + p})
				break
			}
			if _, ok := seen[p]; ok {
				dup = true
			}
			seen[p] = struct{}{}
		}
		if dup {
			issues = append(issues, httpx.ValidationIssue{Path: "permissions", Message: "No se permiten permisos duplicados"})
		}
	}

	if len(issues) > 0 {
		return RoleInput{}, httpx.ValidationError("Datos inválidos", issues...)
	}

	return RoleInput{
		Name:        name,
		Description: desc,
		Permissions: body.Permissions,
	}, nil
}

func (h *Handler) createRole(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	input, err := parseRoleBody(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.CreateRole(r.Context(), authCtx.TenantID, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) updateRole(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	roleID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	input, err := parseRoleBody(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.UpdateRole(r.Context(), authCtx.TenantID, authCtx.RoleID, roleID, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteRole(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	roleID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteRole(r.Context(), authCtx.TenantID, roleID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
