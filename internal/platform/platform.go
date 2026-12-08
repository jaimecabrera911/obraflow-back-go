package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/auth"
	"obraflow-back/internal/crypto"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/middleware"
)

const invitationTTL = 7 * 24 * time.Hour

type ListTenantsQuery struct {
	Status string
	Search string
	Page   int
	Limit  int
}

type PlatformTenantItem struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	MemberCount int       `json:"memberCount"`
	CreatedAt   time.Time `json:"createdAt"`
}

type ListTenantsResponse struct {
	Data []PlatformTenantItem `json:"data"`
	Meta httpx.PaginationMeta `json:"meta"`
}

type PlatformTenantDetail struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	SuspendedAt *time.Time `json:"suspendedAt"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type CreatedTenantSummary struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type CreatedInvitationSummary struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type CreatePlatformTenantResponse struct {
	Tenant     CreatedTenantSummary     `json:"tenant"`
	Invitation CreatedInvitationSummary `json:"invitation"`
}

type Repository interface {
	FindTenants(ctx context.Context, query ListTenantsQuery) (*ListTenantsResponse, error)
	FindTenantByID(ctx context.Context, id string) (*PlatformTenantDetail, error)
	IsMemberOfTenant(ctx context.Context, userID, tenantID string) (bool, error)
	CreateTenantWithSystemRolesAndInvitation(ctx context.Context, name, ownerEmail, superadminUserID, tokenHash string, expiresAt time.Time) (*CreatePlatformTenantResponse, error)
	SuspendTenant(ctx context.Context, id string) (*PlatformTenantDetail, error)
	ReactivateTenant(ctx context.Context, id string) (*PlatformTenantDetail, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindTenants(ctx context.Context, query ListTenantsQuery) (*ListTenantsResponse, error) {
	var where []string
	var args []any
	argIdx := 1

	if query.Status != "" {
		where = append(where, fmt.Sprintf("t.status = $%d", argIdx))
		args = append(args, query.Status)
		argIdx++
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		where = append(where, fmt.Sprintf("t.name ILIKE $%d", argIdx))
		args = append(args, "%"+httpx.EscapeLike(search)+"%")
		argIdx++
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)::int FROM tenants t `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	queryArgs := append(append([]any(nil), args...), query.Limit, (query.Page-1)*query.Limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT t.id, t.name, t.status, count(m.id)::int, t.created_at
		FROM tenants t
		LEFT JOIN memberships m ON m.tenant_id = t.id
		%s
		GROUP BY t.id
		ORDER BY t.created_at DESC, t.name ASC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1), queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PlatformTenantItem, 0)
	for rows.Next() {
		var item PlatformTenantItem
		if err := rows.Scan(&item.ID, &item.Name, &item.Status, &item.MemberCount, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.CreatedAt = item.CreatedAt.UTC()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &ListTenantsResponse{
		Data: items,
		Meta: httpx.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

func (r *PGRepository) FindTenantByID(ctx context.Context, id string) (*PlatformTenantDetail, error) {
	var d PlatformTenantDetail
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, status, suspended_at, created_at, updated_at
		FROM tenants WHERE id = $1
	`, id).Scan(&d.ID, &d.Name, &d.Status, &d.SuspendedAt, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.SuspendedAt = httpx.UTCPtr(d.SuspendedAt)
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return &d, nil
}

func (r *PGRepository) IsMemberOfTenant(ctx context.Context, userID, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM memberships WHERE user_id = $1 AND tenant_id = $2)
	`, userID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGRepository) CreateTenantWithSystemRolesAndInvitation(
	ctx context.Context,
	name, ownerEmail, superadminUserID, tokenHash string,
	expiresAt time.Time,
) (*CreatePlatformTenantResponse, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tenant CreatedTenantSummary
	if err := tx.QueryRow(ctx, `
		INSERT INTO tenants (name, status) VALUES ($1, 'active')
		RETURNING id, name, status
	`, name).Scan(&tenant.ID, &tenant.Name, &tenant.Status); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO branches (tenant_id, name, code, is_default, status)
		VALUES ($1, 'Casa Matriz', 'MATRIZ', true, 'active')
	`, tenant.ID); err != nil {
		return nil, err
	}

	var ownerRoleID string
	for _, sysRole := range auth.SystemRoles {
		var roleID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO roles (tenant_id, name, is_system) VALUES ($1, $2, true) RETURNING id
		`, tenant.ID, sysRole.Name).Scan(&roleID); err != nil {
			return nil, err
		}
		if len(sysRole.Permissions) > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO role_permissions (role_id, permission_key)
				SELECT $1, unnest($2::text[])
			`, roleID, sysRole.Permissions); err != nil {
				return nil, err
			}
		}
		if sysRole.Name == "owner" {
			ownerRoleID = roleID
		}
	}

	var inv CreatedInvitationSummary
	if err := tx.QueryRow(ctx, `
		INSERT INTO invitations (tenant_id, email, role_id, token_hash, invited_by_user_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, email, expires_at
	`, tenant.ID, ownerEmail, ownerRoleID, tokenHash, superadminUserID, expiresAt).
		Scan(&inv.ID, &inv.Email, &inv.ExpiresAt); err != nil {
		return nil, err
	}
	inv.ExpiresAt = inv.ExpiresAt.UTC()

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &CreatePlatformTenantResponse{
		Tenant:     tenant,
		Invitation: inv,
	}, nil
}

func (r *PGRepository) SuspendTenant(ctx context.Context, id string) (*PlatformTenantDetail, error) {
	now := time.Now().UTC()
	var d PlatformTenantDetail
	err := r.pool.QueryRow(ctx, `
		UPDATE tenants SET status = 'suspended', suspended_at = $1, updated_at = $1
		WHERE id = $2
		RETURNING id, name, status, suspended_at, created_at, updated_at
	`, now, id).Scan(&d.ID, &d.Name, &d.Status, &d.SuspendedAt, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return nil, err
	}
	d.SuspendedAt = httpx.UTCPtr(d.SuspendedAt)
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return &d, nil
}

func (r *PGRepository) ReactivateTenant(ctx context.Context, id string) (*PlatformTenantDetail, error) {
	now := time.Now().UTC()
	var d PlatformTenantDetail
	err := r.pool.QueryRow(ctx, `
		UPDATE tenants SET status = 'active', suspended_at = NULL, updated_at = $1
		WHERE id = $2
		RETURNING id, name, status, suspended_at, created_at, updated_at
	`, now, id).Scan(&d.ID, &d.Name, &d.Status, &d.SuspendedAt, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return nil, err
	}
	d.SuspendedAt = httpx.UTCPtr(d.SuspendedAt)
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return &d, nil
}

type Service struct {
	repo   Repository
	mailer mail.Mailer
	appURL string
	logger *slog.Logger
}

func NewService(repo Repository, mailer mail.Mailer, appURL string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{repo: repo, mailer: mailer, appURL: appURL, logger: logger}
}

func (s *Service) ListTenants(ctx context.Context, query ListTenantsQuery) (*ListTenantsResponse, error) {
	return s.repo.FindTenants(ctx, query)
}

func (s *Service) CreateTenant(ctx context.Context, authCtx middleware.AuthContext, name, ownerEmail string) (*CreatePlatformTenantResponse, error) {
	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().UTC().Add(invitationTTL)

	res, err := s.repo.CreateTenantWithSystemRolesAndInvitation(ctx, name, ownerEmail, authCtx.UserID, tokenHash, expiresAt)
	if err != nil {
		return nil, err
	}

	url := s.appURL + "/invitaciones/" + token
	if err := s.mailer.Send(ctx, mail.Message{
		ToEmail:  ownerEmail,
		Subject:  "Invitación a unirte a " + res.Tenant.Name + " en ObraFlow",
		Template: "invitation",
		Data: struct {
			TenantName string
			RoleName   string
			URL        string
		}{TenantName: res.Tenant.Name, RoleName: "owner", URL: url},
	}); err != nil {
		s.logger.Error("No se pudo enviar correo de invitación", "email", ownerEmail, "error", err)
	}

	return res, nil
}

func (s *Service) SuspendTenant(ctx context.Context, authCtx middleware.AuthContext, id string) (*PlatformTenantDetail, error) {
	tenant, err := s.repo.FindTenantByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if tenant == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Tenant no encontrado")
	}
	isMember, err := s.repo.IsMemberOfTenant(ctx, authCtx.UserID, id)
	if err != nil {
		return nil, err
	}
	if isMember {
		return nil, httpx.NewError(http.StatusConflict, "SELF_TENANT_SUSPEND", "No puedes suspender un tenant del que eres miembro")
	}
	if tenant.Status == "suspended" {
		return tenant, nil
	}
	return s.repo.SuspendTenant(ctx, id)
}

func (s *Service) ReactivateTenant(ctx context.Context, id string) (*PlatformTenantDetail, error) {
	tenant, err := s.repo.FindTenantByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if tenant == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Tenant no encontrado")
	}
	if tenant.Status == "active" {
		return tenant, nil
	}
	return s.repo.ReactivateTenant(ctx, id)
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePlatformAdmin()).Get("/platform/tenants", h.listTenants)
	r.With(sec.RequirePlatformAdmin()).Post("/platform/tenants", h.createTenant)
	r.With(sec.RequirePlatformAdmin()).Post("/platform/tenants/{id}/suspend", h.suspendTenant)
	r.With(sec.RequirePlatformAdmin()).Post("/platform/tenants/{id}/reactivate", h.reactivateTenant)
}

func (h *Handler) listTenants(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var issues []httpx.ValidationIssue

	status := q.Get("status")
	if status != "" && status != "active" && status != "suspended" {
		issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "El estado debe ser active o suspended"})
	}
	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > 100 {
		issues = append(issues, httpx.ValidationIssue{Path: "search", Message: "El término de búsqueda no puede superar 100 caracteres"})
	}
	page := 1
	if raw := q.Get("page"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			issues = append(issues, httpx.ValidationIssue{Path: "page", Message: "La página debe ser un entero positivo"})
		} else {
			page = v
		}
	}
	limit := 20
	if raw := q.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > 100 {
			issues = append(issues, httpx.ValidationIssue{Path: "limit", Message: "El límite debe estar entre 1 y 100"})
		} else {
			limit = v
		}
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ListTenants(r.Context(), ListTenantsQuery{
		Status: status,
		Search: search,
		Page:   page,
		Limit:  limit,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) createTenant(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		Name       string `json:"name"`
		OwnerEmail string `json:"ownerEmail"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	name := strings.TrimSpace(body.Name)
	n := utf8.RuneCountInString(name)
	if n < 2 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"})
	} else if n > 120 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre no puede superar 120 caracteres"})
	}
	ownerEmail, ok := httpx.ValidateEmail(body.OwnerEmail)
	if !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "ownerEmail", Message: "Email inválido"})
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateTenant(r.Context(), authCtx, name, ownerEmail)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) suspendTenant(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del tenant debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.SuspendTenant(r.Context(), authCtx, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) reactivateTenant(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del tenant debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.ReactivateTenant(r.Context(), id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
