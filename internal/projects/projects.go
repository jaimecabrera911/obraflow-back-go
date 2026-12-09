package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

var projectCodeRegex = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

type ProjectResponse struct {
	ID               string     `json:"id"`
	BranchID         string     `json:"branchId"`
	ClientID         string     `json:"clientId"`
	DealID           *string    `json:"dealId"`
	BudgetID         *string    `json:"budgetId,omitempty"`
	Code             string     `json:"code"`
	Name             string     `json:"name"`
	Address          string     `json:"address"`
	ClientName       string     `json:"clientName"`
	Status           string     `json:"status"`
	Currency         string     `json:"currency"`
	InitialBudget    int64      `json:"initialBudget"`
	BudgetItemsCount int        `json:"budgetItemsCount"`
	StartDate        *time.Time `json:"startDate"`
	EstimatedEndDate *time.Time `json:"estimatedEndDate"`
	CreatedAt        time.Time  `json:"createdAt"`
}

type CreateDirectProjectInput struct {
	Name          string  `json:"name"`
	Address       string  `json:"address"`
	ClientName    string  `json:"clientName"`
	BudgetID      *string `json:"budgetId"`
	Code          *string `json:"code"`
	Status        *string `json:"status"`
	Currency      *string `json:"currency"`
	InitialBudget *int64  `json:"initialBudget"`
}

type BudgetItemResponse struct {
	ID          string `json:"id"`
	Position    int    `json:"position"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Unit        string `json:"unit"`
	Quantity    int64  `json:"quantity"`
	UnitPrice   int64  `json:"unitPrice"`
	TotalPrice  int64  `json:"totalPrice"`
}

type ProjectBudgetResponse struct {
	ProjectID     string               `json:"projectId"`
	Code          string               `json:"code"`
	Currency      string               `json:"currency"`
	InitialBudget int64                `json:"initialBudget"`
	BudgetItems   []BudgetItemResponse `json:"budgetItems"`
}

type ConvertedDealRef struct {
	ID        string `json:"id"`
	Stage     string `json:"stage"`
	ProjectID string `json:"projectId"`
}

type ConvertedProjectResponse struct {
	Project ProjectResponse  `json:"project"`
	Deal    ConvertedDealRef `json:"deal"`
}

type DealRecord struct {
	ID        string
	BranchID  string
	ClientID  string
	Title     string
	ProjectID *string
}

type ApprovedQuoteItem struct {
	ID          string
	Position    int
	Category    string
	Description string
	Unit        string
	Quantity    int64
	UnitPrice   int64
	TotalPrice  int64
}

type ApprovedQuote struct {
	Currency string
	Total    int64
	Items    []ApprovedQuoteItem
}

type ProjectWithBudget struct {
	ProjectResponse
	BudgetItems []BudgetItemResponse
}

type ConvertDealInput struct {
	ProjectCode      string
	ProjectName      *string
	StartDate        *time.Time
	EstimatedEndDate *time.Time
}

type CreateProjectValues struct {
	BranchID         string
	ClientID         string
	Code             string
	Name             string
	Status           string
	Currency         string
	InitialBudget    int64
	StartDate        *time.Time
	EstimatedEndDate *time.Time
}

type Repository interface {
	FindDealForTenant(ctx context.Context, dealID, tenantID string) (*DealRecord, error)
	FindApprovedQuote(ctx context.Context, dealID, tenantID string) (*ApprovedQuote, error)
	ListProjects(ctx context.Context, tenantID string) ([]ProjectResponse, error)
	CreateDirectProject(ctx context.Context, tenantID string, input CreateDirectProjectInput) (*ProjectResponse, error)
	FindProjectByID(ctx context.Context, id, tenantID string) (*ProjectWithBudget, error)
	CreateProjectFromDeal(ctx context.Context, tenantID, dealID string, values CreateProjectValues, items []ApprovedQuoteItem) (*ProjectWithBudget, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindDealForTenant(ctx context.Context, dealID, tenantID string) (*DealRecord, error) {
	var d DealRecord
	err := r.pool.QueryRow(ctx, `
		SELECT id, branch_id, client_id, title, project_id
		FROM crm_deals WHERE id = $1 AND tenant_id = $2
	`, dealID, tenantID).Scan(&d.ID, &d.BranchID, &d.ClientID, &d.Title, &d.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func (r *PGRepository) FindApprovedQuote(ctx context.Context, dealID, tenantID string) (*ApprovedQuote, error) {
	var quoteID, currency string
	var total int64
	err := r.pool.QueryRow(ctx, `
		SELECT id, currency, total FROM crm_quotes
		WHERE deal_id = $1 AND tenant_id = $2 AND status = 'approved'
		LIMIT 1
	`, dealID, tenantID).Scan(&quoteID, &currency, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := r.pool.Query(ctx, `
		SELECT id, position, category, description, unit, quantity, unit_price, total_price
		FROM crm_quote_items WHERE quote_id = $1 ORDER BY position ASC
	`, quoteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ApprovedQuoteItem, 0)
	for rows.Next() {
		var it ApprovedQuoteItem
		if err := rows.Scan(&it.ID, &it.Position, &it.Category, &it.Description, &it.Unit, &it.Quantity, &it.UnitPrice, &it.TotalPrice); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &ApprovedQuote{Currency: currency, Total: total, Items: items}, nil
}

func (r *PGRepository) ListProjects(ctx context.Context, tenantID string) ([]ProjectResponse, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, COALESCE(branch_id::text, ''), COALESCE(client_id::text, ''), deal_id, budget_id, code, name, address, client_name, status, currency, initial_budget, start_date, estimated_end_date, created_at
		FROM projects
		WHERE tenant_id = $1
		ORDER BY created_at DESC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ProjectResponse, 0)
	for rows.Next() {
		var p ProjectResponse
		if err := rows.Scan(
			&p.ID, &p.BranchID, &p.ClientID, &p.DealID, &p.BudgetID, &p.Code, &p.Name, &p.Address, &p.ClientName, &p.Status,
			&p.Currency, &p.InitialBudget, &p.StartDate, &p.EstimatedEndDate, &p.CreatedAt,
		); err != nil {
			return nil, err
		}
		p.StartDate = httpx.UTCPtr(p.StartDate)
		p.EstimatedEndDate = httpx.UTCPtr(p.EstimatedEndDate)
		p.CreatedAt = p.CreatedAt.UTC()
		items = append(items, p)
	}
	return items, rows.Err()
}

type budgetChapterSeed struct {
	Name       string `json:"name"`
	OrderIndex int    `json:"orderIndex"`
	OrderSnake int    `json:"order_index"`
	Items      []struct {
		Quantity    float64 `json:"quantity"`
		UnitCost    float64 `json:"unitCostInternal"`
		UnitCostSnk float64 `json:"unit_cost_internal"`
	} `json:"items"`
}

func (r *PGRepository) CreateDirectProject(ctx context.Context, tenantID string, input CreateDirectProjectInput) (*ProjectResponse, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	code := fmt.Sprintf("OBRA-%d", time.Now().UTC().UnixMilli()%1000000)
	if input.Code != nil && strings.TrimSpace(*input.Code) != "" {
		code = strings.ToUpper(strings.TrimSpace(*input.Code))
	}
	status := "active"
	if input.Status != nil && strings.TrimSpace(*input.Status) != "" {
		status = strings.TrimSpace(*input.Status)
	}
	currency := "COP"
	if input.Currency != nil && strings.TrimSpace(*input.Currency) != "" {
		currency = strings.ToUpper(strings.TrimSpace(*input.Currency))
	}
	var initialBudget int64
	if input.InitialBudget != nil {
		initialBudget = *input.InitialBudget
	}

	var seededChapters []budgetChapterSeed
	if input.BudgetID != nil && strings.TrimSpace(*input.BudgetID) != "" {
		var rawChapters json.RawMessage
		var budgetClientName string
		err := tx.QueryRow(ctx, `
			SELECT chapters, client_name FROM budgets WHERE id = $1 AND tenant_id = $2
		`, strings.TrimSpace(*input.BudgetID), tenantID).Scan(&rawChapters, &budgetClientName)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			_ = json.Unmarshal(rawChapters, &seededChapters)
			if strings.TrimSpace(input.ClientName) == "" {
				input.ClientName = budgetClientName
			}
			if initialBudget == 0 {
				var total float64
				for _, ch := range seededChapters {
					for _, it := range ch.Items {
						uc := it.UnitCost
						if uc == 0 {
							uc = it.UnitCostSnk
						}
						total += it.Quantity * uc
					}
				}
				initialBudget = int64(total)
			}
		}
	}

	var p ProjectResponse
	err = tx.QueryRow(ctx, `
		INSERT INTO projects (tenant_id, budget_id, code, name, address, client_name, status, currency, initial_budget)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, COALESCE(branch_id::text, ''), COALESCE(client_id::text, ''), deal_id, budget_id, code, name, address, client_name, status, currency, initial_budget, start_date, estimated_end_date, created_at
	`, tenantID, input.BudgetID, code, input.Name, input.Address, input.ClientName, status, currency, initialBudget).Scan(
		&p.ID, &p.BranchID, &p.ClientID, &p.DealID, &p.BudgetID, &p.Code, &p.Name, &p.Address, &p.ClientName, &p.Status,
		&p.Currency, &p.InitialBudget, &p.StartDate, &p.EstimatedEndDate, &p.CreatedAt,
	)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "PROJECT_CODE_ALREADY_EXISTS", "Ya existe un proyecto con ese código")
		}
		return nil, err
	}
	p.StartDate = httpx.UTCPtr(p.StartDate)
	p.EstimatedEndDate = httpx.UTCPtr(p.EstimatedEndDate)
	p.CreatedAt = p.CreatedAt.UTC()

	for idx, ch := range seededChapters {
		orderIdx := ch.OrderIndex
		if orderIdx == 0 {
			orderIdx = ch.OrderSnake
		}
		if orderIdx == 0 {
			orderIdx = idx + 1
		}
		var baseCost float64
		for _, it := range ch.Items {
			uc := it.UnitCost
			if uc == 0 {
				uc = it.UnitCostSnk
			}
			baseCost += it.Quantity * uc
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_costing_chapters (tenant_id, project_id, order_index, name, base_cost)
			VALUES ($1, $2, $3, $4, $5)
		`, tenantID, p.ID, orderIdx, ch.Name, baseCost); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *PGRepository) FindProjectByID(ctx context.Context, id, tenantID string) (*ProjectWithBudget, error) {
	var p ProjectWithBudget
	err := r.pool.QueryRow(ctx, `
		SELECT id, COALESCE(branch_id::text, ''), COALESCE(client_id::text, ''), deal_id, budget_id, code, name, address, client_name, status, currency, initial_budget, start_date, estimated_end_date, created_at
		FROM projects WHERE id = $1 AND tenant_id = $2
	`, id, tenantID).Scan(
		&p.ID, &p.BranchID, &p.ClientID, &p.DealID, &p.BudgetID, &p.Code, &p.Name, &p.Address, &p.ClientName, &p.Status,
		&p.Currency, &p.InitialBudget, &p.StartDate, &p.EstimatedEndDate, &p.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.StartDate = httpx.UTCPtr(p.StartDate)
	p.EstimatedEndDate = httpx.UTCPtr(p.EstimatedEndDate)
	p.CreatedAt = p.CreatedAt.UTC()

	rows, err := r.pool.Query(ctx, `
		SELECT id, position, category, description, unit, quantity, unit_price, total_price
		FROM project_budget_items WHERE project_id = $1 ORDER BY position ASC
	`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	p.BudgetItems = make([]BudgetItemResponse, 0)
	for rows.Next() {
		var item BudgetItemResponse
		if err := rows.Scan(&item.ID, &item.Position, &item.Category, &item.Description, &item.Unit, &item.Quantity, &item.UnitPrice, &item.TotalPrice); err != nil {
			return nil, err
		}
		p.BudgetItems = append(p.BudgetItems, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	p.BudgetItemsCount = len(p.BudgetItems)
	return &p, nil
}

func (r *PGRepository) CreateProjectFromDeal(ctx context.Context, tenantID, dealID string, values CreateProjectValues, items []ApprovedQuoteItem) (*ProjectWithBudget, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var p ProjectWithBudget
	err = tx.QueryRow(ctx, `
		INSERT INTO projects (tenant_id, branch_id, client_id, deal_id, code, name, status, currency, initial_budget, start_date, estimated_end_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, COALESCE(branch_id::text, ''), COALESCE(client_id::text, ''), deal_id, budget_id, code, name, address, client_name, status, currency, initial_budget, start_date, estimated_end_date, created_at
	`, tenantID, values.BranchID, values.ClientID, dealID, values.Code, values.Name, values.Status,
		values.Currency, values.InitialBudget, values.StartDate, values.EstimatedEndDate).Scan(
		&p.ID, &p.BranchID, &p.ClientID, &p.DealID, &p.BudgetID, &p.Code, &p.Name, &p.Address, &p.ClientName, &p.Status,
		&p.Currency, &p.InitialBudget, &p.StartDate, &p.EstimatedEndDate, &p.CreatedAt,
	)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "PROJECT_CODE_ALREADY_EXISTS", "Ya existe un proyecto con ese código")
		}
		return nil, err
	}
	p.StartDate = httpx.UTCPtr(p.StartDate)
	p.EstimatedEndDate = httpx.UTCPtr(p.EstimatedEndDate)
	p.CreatedAt = p.CreatedAt.UTC()

	p.BudgetItems = make([]BudgetItemResponse, 0, len(items))
	for _, it := range items {
		var b BudgetItemResponse
		if err := tx.QueryRow(ctx, `
			INSERT INTO project_budget_items (project_id, source_quote_item_id, position, category, description, unit, quantity, unit_price, total_price)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id, position, category, description, unit, quantity, unit_price, total_price
		`, p.ID, it.ID, it.Position, it.Category, it.Description, it.Unit, it.Quantity, it.UnitPrice, it.TotalPrice).
			Scan(&b.ID, &b.Position, &b.Category, &b.Description, &b.Unit, &b.Quantity, &b.UnitPrice, &b.TotalPrice); err != nil {
			return nil, err
		}
		p.BudgetItems = append(p.BudgetItems, b)
	}
	p.BudgetItemsCount = len(p.BudgetItems)

	if _, err := tx.Exec(ctx, `
		UPDATE crm_deals SET project_id = $1, stage = 'won', updated_at = $2
		WHERE id = $3 AND tenant_id = $4
	`, p.ID, time.Now().UTC(), dealID, tenantID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &p, nil
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) ConvertDealToProject(ctx context.Context, tenantID, dealID string, input ConvertDealInput) (*ConvertedProjectResponse, error) {
	deal, err := s.repo.FindDealForTenant(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if deal == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	if deal.ProjectID != nil {
		return nil, httpx.NewError(http.StatusConflict, "DEAL_ALREADY_CONVERTED", "El trato ya fue convertido a un proyecto")
	}

	approved, err := s.repo.FindApprovedQuote(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if approved == nil {
		return nil, httpx.NewError(http.StatusBadRequest, "NO_APPROVED_QUOTE", "El trato no tiene una cotización aprobada")
	}

	name := deal.Title
	if input.ProjectName != nil {
		name = *input.ProjectName
	}

	project, err := s.repo.CreateProjectFromDeal(ctx, tenantID, dealID, CreateProjectValues{
		BranchID:         deal.BranchID,
		ClientID:         deal.ClientID,
		Code:             input.ProjectCode,
		Name:             name,
		Status:           "planning",
		Currency:         approved.Currency,
		InitialBudget:    approved.Total,
		StartDate:        input.StartDate,
		EstimatedEndDate: input.EstimatedEndDate,
	}, approved.Items)
	if err != nil {
		return nil, err
	}

	return &ConvertedProjectResponse{
		Project: project.ProjectResponse,
		Deal: ConvertedDealRef{
			ID:        deal.ID,
			Stage:     "won",
			ProjectID: project.ID,
		},
	}, nil
}

func (s *Service) ListProjects(ctx context.Context, tenantID string) ([]ProjectResponse, error) {
	return s.repo.ListProjects(ctx, tenantID)
}

func (s *Service) CreateDirectProject(ctx context.Context, tenantID string, input CreateDirectProjectInput) (*ProjectResponse, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Address = strings.TrimSpace(input.Address)
	input.ClientName = strings.TrimSpace(input.ClientName)

	if l := utf8.RuneCountInString(input.Name); l < 2 || l > 150 {
		return nil, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{
			Path:    "name",
			Message: "El nombre del proyecto debe tener entre 2 y 150 caracteres",
		})
	}
	if input.BudgetID != nil {
		trimmed := strings.TrimSpace(*input.BudgetID)
		if trimmed == "" {
			input.BudgetID = nil
		} else {
			input.BudgetID = &trimmed
		}
	}
	return s.repo.CreateDirectProject(ctx, tenantID, input)
}

func (s *Service) GetProject(ctx context.Context, tenantID, id string) (*ProjectResponse, error) {
	p, err := s.repo.FindProjectByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto no existe")
	}
	return &p.ProjectResponse, nil
}

func (s *Service) GetProjectBudget(ctx context.Context, tenantID, id string) (*ProjectBudgetResponse, error) {
	p, err := s.repo.FindProjectByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto no existe")
	}
	return &ProjectBudgetResponse{
		ProjectID:     p.ID,
		Code:          p.Code,
		Currency:      p.Currency,
		InitialBudget: p.InitialBudget,
		BudgetItems:   p.BudgetItems,
	}, nil
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.Route("/crm/projects", func(r chi.Router) {
		r.With(sec.RequirePermissions("projects.view")).Get("/", h.listProjects)
		r.With(sec.RequirePermissions("projects.create")).Post("/", h.createProject)
		r.With(sec.RequirePermissions("projects.view")).Get("/{id}", h.getProject)
		r.With(sec.RequirePermissions("projects.view")).Get("/{id}/budget", h.getProjectBudget)
	})
	r.With(sec.RequirePermissions("crm.deals.manage", "projects.create")).
		Post("/crm/deals/{id}/convert-to-project", h.convertDealToProject)
}

func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	items, err := h.service.ListProjects(r.Context(), authCtx.TenantID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body CreateDirectProjectInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.CreateDirectProject(r.Context(), authCtx.TenantID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) getProject(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetProject(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) getProjectBudget(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetProjectBudget(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) convertDealToProject(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		ProjectCode      string                 `json:"projectCode"`
		ProjectName      *string                `json:"projectName"`
		StartDate        httpx.Optional[string] `json:"startDate"`
		EstimatedEndDate httpx.Optional[string] `json:"estimatedEndDate"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	code := strings.ToUpper(strings.TrimSpace(body.ProjectCode))
	if n := utf8.RuneCountInString(code); n < 3 || n > 30 || !projectCodeRegex.MatchString(code) {
		issues = append(issues, httpx.ValidationIssue{Path: "projectCode", Message: "El código del proyecto debe tener entre 3 y 30 caracteres válidos"})
	}
	var projectName *string
	if body.ProjectName != nil {
		n := strings.TrimSpace(*body.ProjectName)
		if l := utf8.RuneCountInString(n); l < 2 || l > 150 {
			issues = append(issues, httpx.ValidationIssue{Path: "projectName", Message: "El nombre del proyecto debe tener entre 2 y 150 caracteres"})
		} else {
			projectName = &n
		}
	}
	var startDate, endDate *time.Time
	if body.StartDate.Set && body.StartDate.Value != nil {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*body.StartDate.Value))
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "startDate", Message: "La fecha de inicio debe ser ISO 8601 UTC"})
		} else {
			u := t.UTC()
			startDate = &u
		}
	}
	if body.EstimatedEndDate.Set && body.EstimatedEndDate.Value != nil {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*body.EstimatedEndDate.Value))
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "estimatedEndDate", Message: "La fecha de término debe ser ISO 8601 UTC"})
		} else {
			u := t.UTC()
			endDate = &u
		}
	}
	if startDate != nil && endDate != nil && !endDate.After(*startDate) {
		issues = append(issues, httpx.ValidationIssue{Path: "estimatedEndDate", Message: "La fecha de término debe ser posterior a la de inicio"})
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ConvertDealToProject(r.Context(), authCtx.TenantID, dealID, ConvertDealInput{
		ProjectCode:      code,
		ProjectName:      projectName,
		StartDate:        startDate,
		EstimatedEndDate: endDate,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}
