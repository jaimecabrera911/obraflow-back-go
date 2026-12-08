package tenants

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

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

type TenantResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	Role      string    `json:"role"`
}

type Repository interface {
	FindTenantWithRole(ctx context.Context, tenantID, roleID string) (*TenantResponse, error)
	UpdateTenantName(ctx context.Context, tenantID, roleID, name string) (*TenantResponse, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindTenantWithRole(ctx context.Context, tenantID, roleID string) (*TenantResponse, error) {
	var res TenantResponse
	var roleName *string
	err := r.pool.QueryRow(ctx, `
		SELECT t.id, t.name, t.status, t.created_at, ro.name
		FROM tenants t
		LEFT JOIN roles ro ON ro.id = $2
		WHERE t.id = $1
	`, tenantID, roleID).Scan(&res.ID, &res.Name, &res.Status, &res.CreatedAt, &roleName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El tenant no existe")
	}
	if err != nil {
		return nil, err
	}
	if res.Status != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}
	if roleName != nil {
		res.Role = *roleName
	}
	res.CreatedAt = res.CreatedAt.UTC()
	return &res, nil
}

func (r *PGRepository) UpdateTenantName(ctx context.Context, tenantID, roleID, name string) (*TenantResponse, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id = $1`, tenantID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El tenant no existe")
	}
	if err != nil {
		return nil, err
	}
	if status != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	var res TenantResponse
	if err := tx.QueryRow(ctx, `
		UPDATE tenants SET name = $1, updated_at = now()
		WHERE id = $2
		RETURNING id, name, status, created_at
	`, name, tenantID).Scan(&res.ID, &res.Name, &res.Status, &res.CreatedAt); err != nil {
		return nil, err
	}

	var roleName string
	if err := tx.QueryRow(ctx, `SELECT name FROM roles WHERE id = $1`, roleID).Scan(&roleName); err == nil {
		res.Role = roleName
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	res.CreatedAt = res.CreatedAt.UTC()
	return &res, nil
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) GetCurrentTenant(ctx context.Context, authCtx middleware.AuthContext) (*TenantResponse, error) {
	return s.repo.FindTenantWithRole(ctx, authCtx.TenantID, authCtx.RoleID)
}

func (s *Service) UpdateCurrentTenant(ctx context.Context, authCtx middleware.AuthContext, name string) (*TenantResponse, error) {
	return s.repo.UpdateTenantName(ctx, authCtx.TenantID, authCtx.RoleID, name)
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.Route("/tenants", func(r chi.Router) {
		r.With(sec.RequirePermissions("tenant.view")).Get("/current", h.getCurrent)
		r.With(sec.RequirePermissions("tenant.manage")).Patch("/current", h.updateCurrent)
	})
}

func (h *Handler) getCurrent(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	res, err := h.service.GetCurrentTenant(r.Context(), authCtx)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) updateCurrent(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		Name string `json:"name"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	n := utf8.RuneCountInString(name)
	if n < 2 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"}))
		return
	}
	if n > 120 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "name", Message: "El nombre no puede superar 120 caracteres"}))
		return
	}

	res, err := h.service.UpdateCurrentTenant(r.Context(), authCtx, name)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
