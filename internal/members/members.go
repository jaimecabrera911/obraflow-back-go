package members

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

type RoleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type MemberItem struct {
	UserID   string    `json:"userId"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	Role     RoleRef   `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
}

type MemberDetail struct {
	MembershipID string
	UserID       string
	Name         string
	Email        string
	RoleID       string
	RoleName     string
	IsSystemRole bool
	JoinedAt     time.Time
}

type ListMembersQuery struct {
	Page   int
	Limit  int
	Search string
}

type ListMembersResult struct {
	Data []MemberItem         `json:"data"`
	Meta httpx.PaginationMeta `json:"meta"`
}

type Repository interface {
	FindMembers(ctx context.Context, tenantID string, query ListMembersQuery) (*ListMembersResult, error)
	FindMember(ctx context.Context, tenantID, userID string) (*MemberDetail, error)
	FindRole(ctx context.Context, tenantID, roleID string) (*RoleRef, error)
	UpdateMemberRole(ctx context.Context, tenantID, userID, newRoleID string) (*MemberItem, error)
	DeleteMember(ctx context.Context, tenantID, userID string) error
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindMembers(ctx context.Context, tenantID string, query ListMembersQuery) (*ListMembersResult, error) {
	search := strings.TrimSpace(query.Search)
	var total int
	var rows pgx.Rows
	var err error

	if search != "" {
		term := "%" + httpx.EscapeLike(search) + "%"
		if err = r.pool.QueryRow(ctx, `
			SELECT count(*)::int
			FROM memberships m
			INNER JOIN users u ON u.id = m.user_id
			WHERE m.tenant_id = $1 AND (u.name ILIKE $2 OR u.email ILIKE $2)
		`, tenantID, term).Scan(&total); err != nil {
			return nil, err
		}

		rows, err = r.pool.Query(ctx, `
			SELECT u.id, u.name, u.email, ro.id, ro.name, m.created_at
			FROM memberships m
			INNER JOIN users u ON u.id = m.user_id
			INNER JOIN roles ro ON ro.id = m.role_id
			WHERE m.tenant_id = $1 AND (u.name ILIKE $2 OR u.email ILIKE $2)
			ORDER BY m.created_at, u.name
			LIMIT $3 OFFSET $4
		`, tenantID, term, query.Limit, (query.Page-1)*query.Limit)
	} else {
		if err = r.pool.QueryRow(ctx, `
			SELECT count(*)::int FROM memberships WHERE tenant_id = $1
		`, tenantID).Scan(&total); err != nil {
			return nil, err
		}

		rows, err = r.pool.Query(ctx, `
			SELECT u.id, u.name, u.email, ro.id, ro.name, m.created_at
			FROM memberships m
			INNER JOIN users u ON u.id = m.user_id
			INNER JOIN roles ro ON ro.id = m.role_id
			WHERE m.tenant_id = $1
			ORDER BY m.created_at, u.name
			LIMIT $2 OFFSET $3
		`, tenantID, query.Limit, (query.Page-1)*query.Limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]MemberItem, 0)
	for rows.Next() {
		var m MemberItem
		if err := rows.Scan(&m.UserID, &m.Name, &m.Email, &m.Role.ID, &m.Role.Name, &m.JoinedAt); err != nil {
			return nil, err
		}
		m.JoinedAt = m.JoinedAt.UTC()
		items = append(items, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &ListMembersResult{
		Data: items,
		Meta: httpx.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

func (r *PGRepository) FindMember(ctx context.Context, tenantID, userID string) (*MemberDetail, error) {
	var d MemberDetail
	err := r.pool.QueryRow(ctx, `
		SELECT m.id, u.id, u.name, u.email, ro.id, ro.name, ro.is_system, m.created_at
		FROM memberships m
		INNER JOIN users u ON u.id = m.user_id
		INNER JOIN roles ro ON ro.id = m.role_id
		WHERE m.tenant_id = $1 AND m.user_id = $2
	`, tenantID, userID).Scan(&d.MembershipID, &d.UserID, &d.Name, &d.Email, &d.RoleID, &d.RoleName, &d.IsSystemRole, &d.JoinedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *PGRepository) FindRole(ctx context.Context, tenantID, roleID string) (*RoleRef, error) {
	var ref RoleRef
	err := r.pool.QueryRow(ctx, `
		SELECT id, name FROM roles WHERE tenant_id = $1 AND id = $2
	`, tenantID, roleID).Scan(&ref.ID, &ref.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

func (r *PGRepository) UpdateMemberRole(ctx context.Context, tenantID, userID, newRoleID string) (*MemberItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE memberships SET role_id = $1, updated_at = $2
		WHERE tenant_id = $3 AND user_id = $4
	`, newRoleID, time.Now().UTC(), tenantID, userID); err != nil {
		return nil, err
	}

	var m MemberItem
	if err := tx.QueryRow(ctx, `
		SELECT u.id, u.name, u.email, ro.id, ro.name, m.created_at
		FROM memberships m
		INNER JOIN users u ON u.id = m.user_id
		INNER JOIN roles ro ON ro.id = m.role_id
		WHERE m.tenant_id = $1 AND m.user_id = $2
	`, tenantID, userID).Scan(&m.UserID, &m.Name, &m.Email, &m.Role.ID, &m.Role.Name, &m.JoinedAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	m.JoinedAt = m.JoinedAt.UTC()
	return &m, nil
}

func (r *PGRepository) DeleteMember(ctx context.Context, tenantID, userID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM memberships WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID)
	return err
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) ListMembers(ctx context.Context, authCtx middleware.AuthContext, query ListMembersQuery) (*ListMembersResult, error) {
	return s.repo.FindMembers(ctx, authCtx.TenantID, query)
}

func (s *Service) UpdateRole(ctx context.Context, authCtx middleware.AuthContext, targetUserID, roleID string) (*MemberItem, error) {
	member, err := s.repo.FindMember(ctx, authCtx.TenantID, targetUserID)
	if err != nil {
		return nil, err
	}
	if member == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Miembro no encontrado")
	}
	if targetUserID == authCtx.UserID {
		return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "No puedes cambiar tu propio rol")
	}
	if strings.EqualFold(member.RoleName, "owner") {
		return nil, httpx.NewError(http.StatusConflict, "LAST_OWNER", "No se puede modificar el rol del propietario")
	}

	targetRole, err := s.repo.FindRole(ctx, authCtx.TenantID, roleID)
	if err != nil {
		return nil, err
	}
	if targetRole == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Rol no encontrado")
	}
	if strings.EqualFold(targetRole.Name, "owner") {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "No se puede asignar el rol owner")
	}

	return s.repo.UpdateMemberRole(ctx, authCtx.TenantID, targetUserID, roleID)
}

func (s *Service) DeleteMember(ctx context.Context, authCtx middleware.AuthContext, targetUserID string) error {
	if targetUserID != authCtx.UserID && !authCtx.HasPermission("members.remove") {
		return httpx.NewError(http.StatusForbidden, "FORBIDDEN", "No tienes los permisos necesarios")
	}
	member, err := s.repo.FindMember(ctx, authCtx.TenantID, targetUserID)
	if err != nil {
		return err
	}
	if member == nil {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Miembro no encontrado")
	}
	if strings.EqualFold(member.RoleName, "owner") {
		return httpx.NewError(http.StatusConflict, "LAST_OWNER", "No se puede eliminar al propietario del tenant")
	}
	return s.repo.DeleteMember(ctx, authCtx.TenantID, targetUserID)
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("members.view")).Get("/members", h.listMembers)
	r.With(sec.RequirePermissions("members.update_role")).Patch("/members/{userId}", h.updateMemberRole)
	r.With(sec.RequirePermissions()).Delete("/members/{userId}", h.deleteMember)
}

func (h *Handler) listMembers(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue

	page := 1
	if raw := q.Get("page"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "page", Message: "La página debe ser un número entero"})
		} else if v <= 0 {
			issues = append(issues, httpx.ValidationIssue{Path: "page", Message: "La página debe ser mayor a 0"})
		} else {
			page = v
		}
	}

	limit := 20
	if raw := q.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "limit", Message: "El límite debe ser un número entero"})
		} else if v <= 0 {
			issues = append(issues, httpx.ValidationIssue{Path: "limit", Message: "El límite debe ser mayor a 0"})
		} else if v > 100 {
			issues = append(issues, httpx.ValidationIssue{Path: "limit", Message: "El límite no puede superar 100"})
		} else {
			limit = v
		}
	}

	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > 100 {
		issues = append(issues, httpx.ValidationIssue{Path: "search", Message: "El término de búsqueda no puede superar 100 caracteres"})
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ListMembers(r.Context(), authCtx, ListMembersQuery{
		Page:   page,
		Limit:  limit,
		Search: search,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) updateMemberRole(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	targetUserID, err := httpx.ParseUUID(chi.URLParam(r, "userId"), "El ID de usuario debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	var body struct {
		RoleID string `json:"roleId"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	roleID, err := httpx.ParseUUID(body.RoleID, "El ID del rol debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "roleId", Message: "El ID del rol debe ser un UUID válido"}))
		return
	}

	res, err := h.service.UpdateRole(r.Context(), authCtx, targetUserID, roleID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteMember(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	targetUserID, err := httpx.ParseUUID(chi.URLParam(r, "userId"), "El ID de usuario debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteMember(r.Context(), authCtx, targetUserID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
