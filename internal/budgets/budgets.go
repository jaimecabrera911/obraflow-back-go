package budgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

// shortcut: chapters and signature stored as jsonb on budgets; split into child tables if cross-budget item analytics are needed later.
type BudgetResponse struct {
	ID                         string          `json:"id"`
	LeadID                     *string         `json:"leadId,omitempty"`
	DealID                     *string         `json:"dealId,omitempty"`
	ClientName                 string          `json:"clientName"`
	Title                      string          `json:"title"`
	Version                    int             `json:"version"`
	Status                     string          `json:"status"`
	TaxScheme                  string          `json:"taxScheme"`
	AdminPercentage            float64         `json:"adminPercentage"`
	ContingencyPercentage      float64         `json:"contingencyPercentage"`
	UtilityPercentage          float64         `json:"utilityPercentage"`
	VatPercentage              float64         `json:"vatPercentage"`
	SellerCommissionPercentage float64         `json:"sellerCommissionPercentage"`
	SellerName                 *string         `json:"sellerName,omitempty"`
	Chapters                   json.RawMessage `json:"chapters"`
	Signature                  json.RawMessage `json:"signature,omitempty"`
	CreatedAt                  time.Time       `json:"createdAt"`
	UpdatedAt                  time.Time       `json:"updatedAt"`
}

type SaveBudgetInput struct {
	ID                         *string
	DealID                     *string
	LeadRef                    string
	ClientName                 string
	Title                      string
	Version                    int
	Status                     string
	TaxScheme                  string
	AdminPercentage            float64
	ContingencyPercentage      float64
	UtilityPercentage          float64
	VatPercentage              float64
	SellerCommissionPercentage float64
	SellerName                 *string
	Chapters                   json.RawMessage
	Signature                  json.RawMessage
}

type ListQuery struct {
	DealID string
	Search string
}

type Repository interface {
	DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error)
	List(ctx context.Context, tenantID string, query ListQuery) ([]BudgetResponse, error)
	FindByID(ctx context.Context, id, tenantID string) (*BudgetResponse, error)
	Create(ctx context.Context, tenantID, userID string, input SaveBudgetInput) (*BudgetResponse, error)
	Update(ctx context.Context, id, tenantID string, input SaveBudgetInput) (*BudgetResponse, error)
	Delete(ctx context.Context, id, tenantID string) (bool, error)
	EnsureProjectForApprovedBudget(ctx context.Context, tenantID string, budget *BudgetResponse) error
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_deals WHERE id = $1 AND tenant_id = $2)`, dealID, tenantID).Scan(&exists)
	return exists, err
}

const selectCols = `id, COALESCE(deal_id::text, lead_ref), deal_id::text, client_name, title, version, status, tax_scheme, admin_percentage, contingency_percentage, utility_percentage, vat_percentage, seller_commission_percentage, seller_name, chapters, signature, created_at, updated_at`

func scanBudget(row pgx.Row) (BudgetResponse, error) {
	var b BudgetResponse
	var sig []byte
	err := row.Scan(
		&b.ID, &b.LeadID, &b.DealID, &b.ClientName, &b.Title, &b.Version, &b.Status, &b.TaxScheme,
		&b.AdminPercentage, &b.ContingencyPercentage, &b.UtilityPercentage, &b.VatPercentage, &b.SellerCommissionPercentage,
		&b.SellerName, &b.Chapters, &sig, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return BudgetResponse{}, err
	}
	if len(b.Chapters) == 0 {
		b.Chapters = json.RawMessage(`[]`)
	}
	if len(sig) > 0 && string(sig) != "null" {
		b.Signature = json.RawMessage(sig)
	}
	b.CreatedAt = b.CreatedAt.UTC()
	b.UpdatedAt = b.UpdatedAt.UTC()
	return b, nil
}

func (r *PGRepository) List(ctx context.Context, tenantID string, query ListQuery) ([]BudgetResponse, error) {
	where := []string{"tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2
	if query.DealID != "" {
		where = append(where, fmt.Sprintf("deal_id = $%d", argIdx))
		args = append(args, query.DealID)
		argIdx++
	}
	if query.Search != "" {
		where = append(where, fmt.Sprintf("(title ILIKE $%d OR client_name ILIKE $%d)", argIdx, argIdx))
		args = append(args, "%"+httpx.EscapeLike(query.Search)+"%")
	}

	rows, err := r.pool.Query(ctx, `SELECT `+selectCols+` FROM budgets WHERE `+strings.Join(where, " AND ")+` ORDER BY updated_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]BudgetResponse, 0)
	for rows.Next() {
		item, err := scanBudget(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *PGRepository) FindByID(ctx context.Context, id, tenantID string) (*BudgetResponse, error) {
	item, err := scanBudget(r.pool.QueryRow(ctx, `SELECT `+selectCols+` FROM budgets WHERE id = $1 AND tenant_id = $2`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func nullableJSON(raw json.RawMessage) *string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	s := string(raw)
	return &s
}

func (r *PGRepository) Create(ctx context.Context, tenantID, userID string, input SaveBudgetInput) (*BudgetResponse, error) {
	id := uuid.NewString()
	if input.ID != nil {
		id = *input.ID
	}
	now := time.Now().UTC()
	var leadRef *string
	if input.LeadRef != "" {
		leadRef = &input.LeadRef
	}
	item, err := scanBudget(r.pool.QueryRow(ctx, `
		INSERT INTO budgets (
			id, tenant_id, deal_id, lead_ref, client_name, title, version, status, tax_scheme,
			admin_percentage, contingency_percentage, utility_percentage, vat_percentage, seller_commission_percentage,
			seller_name, chapters, signature, created_by, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16::jsonb, $17::jsonb, $18, $19, $19)
		RETURNING `+selectCols,
		id, tenantID, input.DealID, leadRef, input.ClientName, input.Title, input.Version, input.Status, input.TaxScheme,
		input.AdminPercentage, input.ContingencyPercentage, input.UtilityPercentage, input.VatPercentage, input.SellerCommissionPercentage,
		input.SellerName, string(input.Chapters), nullableJSON(input.Signature), userID, now,
	))
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PGRepository) Update(ctx context.Context, id, tenantID string, input SaveBudgetInput) (*BudgetResponse, error) {
	var leadRef *string
	if input.LeadRef != "" {
		leadRef = &input.LeadRef
	}
	item, err := scanBudget(r.pool.QueryRow(ctx, `
		UPDATE budgets
		SET deal_id = COALESCE($1, deal_id),
		    lead_ref = COALESCE($2, lead_ref),
		    client_name = $3,
		    title = $4,
		    version = $5,
		    status = $6,
		    tax_scheme = $7,
		    admin_percentage = $8,
		    contingency_percentage = $9,
		    utility_percentage = $10,
		    vat_percentage = $11,
		    seller_commission_percentage = $12,
		    seller_name = COALESCE($13, seller_name),
		    chapters = $14::jsonb,
		    signature = $15::jsonb,
		    updated_at = $16
		WHERE id = $17 AND tenant_id = $18
		RETURNING `+selectCols,
		input.DealID, leadRef, input.ClientName, input.Title, input.Version, input.Status, input.TaxScheme,
		input.AdminPercentage, input.ContingencyPercentage, input.UtilityPercentage, input.VatPercentage, input.SellerCommissionPercentage,
		input.SellerName, string(input.Chapters), nullableJSON(input.Signature), time.Now().UTC(), id, tenantID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PGRepository) Delete(ctx context.Context, id, tenantID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM budgets WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type approvedChapterSeed struct {
	Name       string `json:"name"`
	OrderIndex int    `json:"orderIndex"`
	OrderSnake int    `json:"order_index"`
	Items      []struct {
		Quantity    float64 `json:"quantity"`
		UnitCost    float64 `json:"unitCostInternal"`
		UnitCostSnk float64 `json:"unit_cost_internal"`
	} `json:"items"`
}

func (r *PGRepository) EnsureProjectForApprovedBudget(ctx context.Context, tenantID string, budget *BudgetResponse) error {
	if budget == nil || (budget.Status != "approved" && budget.Status != "frozen") {
		return nil
	}

	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE tenant_id = $1 AND budget_id = $2)`, tenantID, budget.ID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}

	var chapters []approvedChapterSeed
	_ = json.Unmarshal(budget.Chapters, &chapters)

	var totalDirectCost float64
	for _, ch := range chapters {
		for _, it := range ch.Items {
			uc := it.UnitCost
			if uc == 0 {
				uc = it.UnitCostSnk
			}
			totalDirectCost += it.Quantity * uc
		}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	code := fmt.Sprintf("OBRA-%d", time.Now().UTC().UnixMilli()%1000000)
	var projectID string
	err = tx.QueryRow(ctx, `
		INSERT INTO projects (tenant_id, budget_id, code, name, address, client_name, status, currency, initial_budget)
		VALUES ($1, $2, $3, $4, $5, $6, 'active', 'COP', $7)
		RETURNING id
	`, tenantID, budget.ID, code, budget.Title, "Dirección por confirmar", budget.ClientName, int64(totalDirectCost)).Scan(&projectID)
	if err != nil {
		return err
	}

	for idx, ch := range chapters {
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
		`, tenantID, projectID, orderIdx, ch.Name, baseCost); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context, tenantID string, query ListQuery) ([]BudgetResponse, error) {
	return s.repo.List(ctx, tenantID, query)
}

func (s *Service) Get(ctx context.Context, tenantID, id string) (*BudgetResponse, error) {
	item, err := s.repo.FindByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El presupuesto no existe")
	}
	return item, nil
}

func (s *Service) Create(ctx context.Context, tenantID, userID string, input SaveBudgetInput) (*BudgetResponse, error) {
	if input.DealID != nil {
		exists, err := s.repo.DealExistsForTenant(ctx, *input.DealID, tenantID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato asociado no existe")
		}
	}
	res, err := s.repo.Create(ctx, tenantID, userID, input)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "Ya existe un presupuesto con ese ID")
		}
		return nil, err
	}
	if err := s.repo.EnsureProjectForApprovedBudget(ctx, tenantID, res); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) Update(ctx context.Context, tenantID, id string, input SaveBudgetInput) (*BudgetResponse, error) {
	if input.DealID != nil {
		exists, err := s.repo.DealExistsForTenant(ctx, *input.DealID, tenantID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato asociado no existe")
		}
	}
	res, err := s.repo.Update(ctx, id, tenantID, input)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El presupuesto no existe")
	}
	if err := s.repo.EnsureProjectForApprovedBudget(ctx, tenantID, res); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) Delete(ctx context.Context, tenantID, id string) error {
	deleted, err := s.repo.Delete(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El presupuesto no existe")
	}
	return nil
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("crm.quotes.view")).Get("/budgets", h.list)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Post("/budgets", h.create)
	r.With(sec.RequirePermissions("crm.quotes.view")).Get("/budgets/{id}", h.get)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Put("/budgets/{id}", h.update)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Delete("/budgets/{id}", h.delete)
}

type budgetPayload struct {
	ID                         *string         `json:"id"`
	LeadID                     *string         `json:"leadId"`
	ClientName                 string          `json:"clientName"`
	Title                      string          `json:"title"`
	Version                    int             `json:"version"`
	Status                     string          `json:"status"`
	TaxScheme                  string          `json:"taxScheme"`
	AdminPercentage            *float64        `json:"adminPercentage"`
	ContingencyPercentage      *float64        `json:"contingencyPercentage"`
	UtilityPercentage          *float64        `json:"utilityPercentage"`
	VatPercentage              *float64        `json:"vatPercentage"`
	SellerCommissionPercentage *float64        `json:"sellerCommissionPercentage"`
	SellerName                 *string         `json:"sellerName"`
	Chapters                   json.RawMessage `json:"chapters"`
	Signature                  json.RawMessage `json:"signature"`
}

var validStatuses = map[string]struct{}{
	"draft":    {},
	"sent":     {},
	"approved": {},
	"frozen":   {},
}

var validTaxSchemes = map[string]struct{}{
	"aiu":    {},
	"iva":    {},
	"exempt": {},
}

func resolvePct(ptr *float64, fallback float64, path string, issues *[]httpx.ValidationIssue) float64 {
	if ptr == nil {
		return fallback
	}
	v := *ptr
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
		*issues = append(*issues, httpx.ValidationIssue{Path: path, Message: "El porcentaje debe estar entre 0 y 100"})
		return fallback
	}
	return v
}

func parseSaveBudgetPayload(r *http.Request, allowID bool) (SaveBudgetInput, error) {
	var body budgetPayload
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		return SaveBudgetInput{}, err
	}

	var issues []httpx.ValidationIssue
	var idPtr *string
	if allowID && body.ID != nil && strings.TrimSpace(*body.ID) != "" {
		parsed, err := httpx.ParseUUID(*body.ID, "El ID del presupuesto debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "id", Message: "El ID del presupuesto debe ser un UUID válido"})
		} else {
			idPtr = &parsed
		}
	}

	title := strings.TrimSpace(body.Title)
	if n := utf8.RuneCountInString(title); n < 2 || n > 200 {
		issues = append(issues, httpx.ValidationIssue{Path: "title", Message: "El título debe tener entre 2 y 200 caracteres"})
	}
	clientName := strings.TrimSpace(body.ClientName)
	if n := utf8.RuneCountInString(clientName); n < 2 || n > 150 {
		issues = append(issues, httpx.ValidationIssue{Path: "clientName", Message: "El nombre del cliente debe tener entre 2 y 150 caracteres"})
	}

	version := body.Version
	if version <= 0 {
		version = 1
	}

	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = "draft"
	} else if _, ok := validStatuses[status]; !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "Estado inválido; use draft, sent, approved o frozen"})
	}

	taxScheme := strings.TrimSpace(body.TaxScheme)
	if taxScheme == "" {
		taxScheme = "aiu"
	} else if _, ok := validTaxSchemes[taxScheme]; !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "taxScheme", Message: "Esquema tributario inválido; use aiu, iva o exempt"})
	}

	adminPct := resolvePct(body.AdminPercentage, 10, "adminPercentage", &issues)
	contPct := resolvePct(body.ContingencyPercentage, 5, "contingencyPercentage", &issues)
	utilPct := resolvePct(body.UtilityPercentage, 5, "utilityPercentage", &issues)
	vatPct := resolvePct(body.VatPercentage, 19, "vatPercentage", &issues)
	commPct := resolvePct(body.SellerCommissionPercentage, 3, "sellerCommissionPercentage", &issues)

	var sellerName *string
	if body.SellerName != nil {
		trimmed := strings.TrimSpace(*body.SellerName)
		if trimmed != "" {
			if utf8.RuneCountInString(trimmed) > 120 {
				issues = append(issues, httpx.ValidationIssue{Path: "sellerName", Message: "El nombre del asesor no puede superar 120 caracteres"})
			} else {
				sellerName = &trimmed
			}
		}
	}

	var leadRef string
	var dealID *string
	if body.LeadID != nil {
		leadRef = strings.TrimSpace(*body.LeadID)
		if parsedDeal, err := uuid.Parse(leadRef); err == nil {
			s := parsedDeal.String()
			dealID = &s
		}
	}

	chaptersRaw := body.Chapters
	if len(chaptersRaw) == 0 || string(chaptersRaw) == "null" {
		chaptersRaw = json.RawMessage(`[]`)
	} else {
		var arr []json.RawMessage
		if err := json.Unmarshal(chaptersRaw, &arr); err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "chapters", Message: "chapters debe ser un arreglo JSON válido"})
		}
	}

	var sigRaw json.RawMessage
	if len(body.Signature) > 0 && string(body.Signature) != "null" {
		var obj map[string]any
		if err := json.Unmarshal(body.Signature, &obj); err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "signature", Message: "signature debe ser un objeto JSON válido"})
		} else {
			sigRaw = body.Signature
		}
	}

	if len(issues) > 0 {
		return SaveBudgetInput{}, httpx.ValidationError("Datos inválidos", issues...)
	}

	return SaveBudgetInput{
		ID:                         idPtr,
		DealID:                     dealID,
		LeadRef:                    leadRef,
		ClientName:                 clientName,
		Title:                      title,
		Version:                    version,
		Status:                     status,
		TaxScheme:                  taxScheme,
		AdminPercentage:            adminPct,
		ContingencyPercentage:      contPct,
		UtilityPercentage:          utilPct,
		VatPercentage:              vatPct,
		SellerCommissionPercentage: commPct,
		SellerName:                 sellerName,
		Chapters:                   chaptersRaw,
		Signature:                  sigRaw,
	}, nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue
	dealID := q.Get("dealId")
	if dealID != "" {
		parsed, err := httpx.ParseUUID(dealID, "El ID del trato debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "dealId", Message: "El ID del trato debe ser un UUID válido"})
		} else {
			dealID = parsed
		}
	}
	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > 100 {
		issues = append(issues, httpx.ValidationIssue{Path: "search", Message: "La búsqueda no puede superar 100 caracteres"})
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	items, err := h.service.List(r.Context(), authCtx.TenantID, ListQuery{DealID: dealID, Search: search})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del presupuesto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.Get(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	input, err := parseSaveBudgetPayload(r, true)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.Create(r.Context(), authCtx.TenantID, authCtx.UserID, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del presupuesto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	input, err := parseSaveBudgetPayload(r, false)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.Update(r.Context(), authCtx.TenantID, id, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del presupuesto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), authCtx.TenantID, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
