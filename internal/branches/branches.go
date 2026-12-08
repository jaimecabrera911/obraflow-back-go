package branches

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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

var branchCodeRegex = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

type Branch struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenantId"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	IsDefault bool      `json:"isDefault"`
	Status    string    `json:"status"`
	Address   *string   `json:"address"`
	City      *string   `json:"city"`
	Phone     *string   `json:"phone"`
	Email     *string   `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ListBranchesQuery struct {
	Status string
	Search string
	Page   int
	Limit  int
}

type ListBranchesResult struct {
	Data []Branch             `json:"data"`
	Meta httpx.PaginationMeta `json:"meta"`
}

type CreateBranchInput struct {
	Name    string
	Code    string
	Address *string
	City    *string
	Phone   *string
	Email   *string
}

type UpdateBranchInput struct {
	Name    *string
	Code    *string
	Status  *string
	Address httpx.Optional[string]
	City    httpx.Optional[string]
	Phone   httpx.Optional[string]
	Email   httpx.Optional[string]
}

type Repository interface {
	ListBranches(ctx context.Context, tenantID string, query ListBranchesQuery) (*ListBranchesResult, error)
	FindBranchByID(ctx context.Context, id, tenantID string) (*Branch, error)
	FindBranchByCode(ctx context.Context, code, tenantID string) (*Branch, error)
	CreateBranch(ctx context.Context, tenantID string, input CreateBranchInput) (*Branch, error)
	UpdateBranch(ctx context.Context, id, tenantID string, input UpdateBranchInput) (*Branch, error)
	SetDefaultBranch(ctx context.Context, id, tenantID string) (*Branch, error)
	DeleteBranch(ctx context.Context, id, tenantID string) error
	CountReferences(ctx context.Context, id, tenantID string) (int, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func scanBranch(row pgx.Row) (*Branch, error) {
	var b Branch
	err := row.Scan(
		&b.ID, &b.TenantID, &b.Name, &b.Code, &b.IsDefault, &b.Status,
		&b.Address, &b.City, &b.Phone, &b.Email, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	b.CreatedAt = b.CreatedAt.UTC()
	b.UpdatedAt = b.UpdatedAt.UTC()
	return &b, nil
}

const branchColumns = `id, tenant_id, name, code, is_default, status, address, city, phone, email, created_at, updated_at`

func (r *PGRepository) ListBranches(ctx context.Context, tenantID string, query ListBranchesQuery) (*ListBranchesResult, error) {
	where := []string{"tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2

	if query.Status != "" {
		where = append(where, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, query.Status)
		argIdx++
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		where = append(where, fmt.Sprintf("(name ILIKE $%d OR code ILIKE $%d)", argIdx, argIdx))
		args = append(args, "%"+httpx.EscapeLike(search)+"%")
		argIdx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)::int FROM branches WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	queryArgs := append(append([]any(nil), args...), query.Limit, (query.Page-1)*query.Limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT %s FROM branches
		WHERE %s
		ORDER BY is_default DESC, name ASC
		LIMIT $%d OFFSET $%d
	`, branchColumns, whereSQL, argIdx, argIdx+1), queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]Branch, 0)
	for rows.Next() {
		b, err := scanBranch(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &ListBranchesResult{
		Data: list,
		Meta: httpx.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

func (r *PGRepository) FindBranchByID(ctx context.Context, id, tenantID string) (*Branch, error) {
	b, err := scanBranch(r.pool.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM branches WHERE id = $1 AND tenant_id = $2`, branchColumns), id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func (r *PGRepository) FindBranchByCode(ctx context.Context, code, tenantID string) (*Branch, error) {
	b, err := scanBranch(r.pool.QueryRow(ctx, fmt.Sprintf(`SELECT %s FROM branches WHERE code = $1 AND tenant_id = $2`, branchColumns), code, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return b, err
}

func (r *PGRepository) CreateBranch(ctx context.Context, tenantID string, input CreateBranchInput) (*Branch, error) {
	b, err := scanBranch(r.pool.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO branches (tenant_id, name, code, address, city, phone, email, is_default, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, false, 'active')
		RETURNING %s
	`, branchColumns), tenantID, input.Name, input.Code, input.Address, input.City, input.Phone, input.Email))
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "BRANCH_CODE_ALREADY_EXISTS", "Ya existe una sucursal con ese código")
		}
		return nil, err
	}
	return b, nil
}

func (r *PGRepository) UpdateBranch(ctx context.Context, id, tenantID string, input UpdateBranchInput) (*Branch, error) {
	sets := []string{"updated_at = $1"}
	args := []any{time.Now().UTC()}
	argIdx := 2

	add := func(col string, val any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}
	if input.Name != nil {
		add("name", *input.Name)
	}
	if input.Code != nil {
		add("code", *input.Code)
	}
	if input.Status != nil {
		add("status", *input.Status)
	}
	if input.Address.Set {
		add("address", input.Address.Value)
	}
	if input.City.Set {
		add("city", input.City.Value)
	}
	if input.Phone.Set {
		add("phone", input.Phone.Value)
	}
	if input.Email.Set {
		add("email", input.Email.Value)
	}

	args = append(args, id, tenantID)
	b, err := scanBranch(r.pool.QueryRow(ctx, fmt.Sprintf(`
		UPDATE branches SET %s
		WHERE id = $%d AND tenant_id = $%d
		RETURNING %s
	`, strings.Join(sets, ", "), argIdx, argIdx+1, branchColumns), args...))
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "BRANCH_CODE_ALREADY_EXISTS", "Ya existe una sucursal con ese código")
		}
		return nil, err
	}
	return b, nil
}

func (r *PGRepository) SetDefaultBranch(ctx context.Context, id, tenantID string) (*Branch, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE branches SET is_default = false, updated_at = $1
		WHERE tenant_id = $2 AND is_default = true
	`, now, tenantID); err != nil {
		return nil, err
	}

	b, err := scanBranch(tx.QueryRow(ctx, fmt.Sprintf(`
		UPDATE branches SET is_default = true, updated_at = $1
		WHERE id = $2 AND tenant_id = $3
		RETURNING %s
	`, branchColumns), now, id, tenantID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return b, nil
}

func (r *PGRepository) DeleteBranch(ctx context.Context, id, tenantID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM branches WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	return err
}

func (r *PGRepository) CountReferences(ctx context.Context, id, tenantID string) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM crm_clients WHERE branch_id = $1 AND tenant_id = $2
	`, id, tenantID).Scan(&count)
	return count, err
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) ListBranches(ctx context.Context, tenantID string, query ListBranchesQuery) (*ListBranchesResult, error) {
	return s.repo.ListBranches(ctx, tenantID, query)
}

func (s *Service) GetBranchByID(ctx context.Context, tenantID, id string) (*Branch, error) {
	branch, err := s.repo.FindBranchByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if branch == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La sucursal no existe")
	}
	return branch, nil
}

func (s *Service) CreateBranch(ctx context.Context, tenantID string, input CreateBranchInput) (*Branch, error) {
	existing, err := s.repo.FindBranchByCode(ctx, input.Code, tenantID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, httpx.NewError(http.StatusConflict, "BRANCH_CODE_ALREADY_EXISTS", "Ya existe una sucursal con ese código")
	}
	return s.repo.CreateBranch(ctx, tenantID, input)
}

func (s *Service) UpdateBranch(ctx context.Context, tenantID, id string, input UpdateBranchInput) (*Branch, error) {
	branch, err := s.repo.FindBranchByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if branch == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La sucursal no existe")
	}
	if branch.IsDefault && input.Status != nil && *input.Status == "inactive" {
		return nil, httpx.NewError(http.StatusConflict, "CANNOT_DEACTIVATE_DEFAULT_BRANCH", "No se puede desactivar la sucursal por defecto")
	}
	if input.Code != nil && !strings.EqualFold(*input.Code, branch.Code) {
		existing, err := s.repo.FindBranchByCode(ctx, *input.Code, tenantID)
		if err != nil {
			return nil, err
		}
		if existing != nil && existing.ID != id {
			return nil, httpx.NewError(http.StatusConflict, "BRANCH_CODE_ALREADY_EXISTS", "Ya existe una sucursal con ese código")
		}
	}
	return s.repo.UpdateBranch(ctx, id, tenantID, input)
}

func (s *Service) SetDefaultBranch(ctx context.Context, tenantID, id string) (*Branch, error) {
	branch, err := s.repo.FindBranchByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if branch == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La sucursal no existe")
	}
	if branch.Status == "inactive" {
		return nil, httpx.NewError(http.StatusBadRequest, "BRANCH_INACTIVE", "No se puede establecer como predeterminada una sucursal inactiva")
	}
	if branch.IsDefault {
		return branch, nil
	}
	return s.repo.SetDefaultBranch(ctx, id, tenantID)
}

func (s *Service) DeleteBranch(ctx context.Context, tenantID, id string) error {
	branch, err := s.repo.FindBranchByID(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if branch == nil {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La sucursal no existe")
	}
	if branch.IsDefault {
		return httpx.NewError(http.StatusConflict, "CANNOT_DELETE_DEFAULT_BRANCH", "No se puede eliminar la sucursal por defecto")
	}
	refs, err := s.repo.CountReferences(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if refs > 0 {
		return httpx.NewError(http.StatusConflict, "BRANCH_IN_USE", "La sucursal tiene registros asociados y no puede ser eliminada")
	}
	return s.repo.DeleteBranch(ctx, id, tenantID)
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("branches.view")).Get("/branches", h.listBranches)
	r.With(sec.RequirePermissions("branches.manage")).Post("/branches", h.createBranch)
	r.With(sec.RequirePermissions("branches.view")).Get("/branches/{id}", h.getBranchByID)
	r.With(sec.RequirePermissions("branches.manage")).Patch("/branches/{id}", h.updateBranch)
	r.With(sec.RequirePermissions("branches.manage")).Post("/branches/{id}/set-default", h.setDefaultBranch)
	r.With(sec.RequirePermissions("branches.manage")).Delete("/branches/{id}", h.deleteBranch)
}

func validateOptionalText(field string, opt httpx.Optional[string], max int, msg string, issues *[]httpx.ValidationIssue) httpx.Optional[string] {
	if !opt.Set || opt.Value == nil {
		return opt
	}
	trimmed := strings.TrimSpace(*opt.Value)
	if utf8.RuneCountInString(trimmed) > max {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: msg})
		return opt
	}
	return httpx.Optional[string]{Set: true, Value: &trimmed}
}

func validateOptionalEmail(field string, opt httpx.Optional[string], issues *[]httpx.ValidationIssue) httpx.Optional[string] {
	if !opt.Set || opt.Value == nil {
		return opt
	}
	trimmed := strings.TrimSpace(*opt.Value)
	if trimmed == "" {
		return httpx.Optional[string]{Set: true, Value: nil}
	}
	if utf8.RuneCountInString(trimmed) > 255 {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: "El correo electrónico no puede superar 255 caracteres"})
		return opt
	}
	normalized, ok := httpx.ValidateEmail(trimmed)
	if !ok {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: "El correo electrónico no es válido"})
		return opt
	}
	return httpx.Optional[string]{Set: true, Value: &normalized}
}

func (h *Handler) listBranches(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue

	status := q.Get("status")
	if status != "" && status != "active" && status != "inactive" {
		issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "El estado debe ser 'active' o 'inactive'"})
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

	res, err := h.service.ListBranches(r.Context(), authCtx.TenantID, ListBranchesQuery{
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

func (h *Handler) createBranch(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		Name    string                 `json:"name"`
		Code    string                 `json:"code"`
		Address httpx.Optional[string] `json:"address"`
		City    httpx.Optional[string] `json:"city"`
		Phone   httpx.Optional[string] `json:"phone"`
		Email   httpx.Optional[string] `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	name := strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 120 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener entre 2 y 120 caracteres"})
	}
	code := strings.ToUpper(strings.TrimSpace(body.Code))
	if n := utf8.RuneCountInString(code); n < 2 || n > 20 || !branchCodeRegex.MatchString(code) {
		issues = append(issues, httpx.ValidationIssue{Path: "code", Message: "El código debe tener entre 2 y 20 caracteres alfanuméricos o guiones"})
	}
	addr := validateOptionalText("address", body.Address, 255, "La dirección no puede superar 255 caracteres", &issues)
	city := validateOptionalText("city", body.City, 100, "La ciudad no puede superar 100 caracteres", &issues)
	phone := validateOptionalText("phone", body.Phone, 30, "El teléfono no puede superar 30 caracteres", &issues)
	email := validateOptionalEmail("email", body.Email, &issues)

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateBranch(r.Context(), authCtx.TenantID, CreateBranchInput{
		Name:    name,
		Code:    code,
		Address: addr.Value,
		City:    city.Value,
		Phone:   phone.Value,
		Email:   email.Value,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) getBranchByID(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetBranchByID(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) updateBranch(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	var body struct {
		Name    *string                `json:"name"`
		Code    *string                `json:"code"`
		Status  *string                `json:"status"`
		Address httpx.Optional[string] `json:"address"`
		City    httpx.Optional[string] `json:"city"`
		Phone   httpx.Optional[string] `json:"phone"`
		Email   httpx.Optional[string] `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	if body.Name == nil && body.Code == nil && body.Status == nil &&
		!body.Address.Set && !body.City.Set && !body.Phone.Set && !body.Email.Set {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "", Message: "Debe enviar al menos un campo para actualizar"}))
		return
	}

	var issues []httpx.ValidationIssue
	var input UpdateBranchInput
	if body.Name != nil {
		v := strings.TrimSpace(*body.Name)
		if n := utf8.RuneCountInString(v); n < 2 || n > 120 {
			issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener entre 2 y 120 caracteres"})
		} else {
			input.Name = &v
		}
	}
	if body.Code != nil {
		v := strings.ToUpper(strings.TrimSpace(*body.Code))
		if n := utf8.RuneCountInString(v); n < 2 || n > 20 || !branchCodeRegex.MatchString(v) {
			issues = append(issues, httpx.ValidationIssue{Path: "code", Message: "El código debe tener entre 2 y 20 caracteres alfanuméricos o guiones"})
		} else {
			input.Code = &v
		}
	}
	if body.Status != nil {
		if *body.Status != "active" && *body.Status != "inactive" {
			issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "El estado debe ser 'active' o 'inactive'"})
		} else {
			input.Status = body.Status
		}
	}
	input.Address = validateOptionalText("address", body.Address, 255, "La dirección no puede superar 255 caracteres", &issues)
	input.City = validateOptionalText("city", body.City, 100, "La ciudad no puede superar 100 caracteres", &issues)
	input.Phone = validateOptionalText("phone", body.Phone, 30, "El teléfono no puede superar 30 caracteres", &issues)
	input.Email = validateOptionalEmail("email", body.Email, &issues)

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UpdateBranch(r.Context(), authCtx.TenantID, id, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) setDefaultBranch(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.SetDefaultBranch(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteBranch(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteBranch(r.Context(), authCtx.TenantID, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
