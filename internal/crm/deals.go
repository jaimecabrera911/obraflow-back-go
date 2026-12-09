package crm

import (
	"context"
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

var currencyRegex = regexp.MustCompile(`^[A-Za-z]{3}$`)

// DefaultCurrency is the fallback currency applied when a request omits it.
const DefaultCurrency = "COP"

var DealStages = []string{
	"prospecting",
	"site_visit",
	"budgeting",
	"proposal_sent",
	"negotiation",
	"won",
	"lost",
}

var dealStageNames = map[string]string{
	"prospecting":   "Prospección",
	"site_visit":    "Visita a terreno",
	"budgeting":     "Elaboración de presupuesto",
	"proposal_sent": "Propuesta económica enviada",
	"negotiation":   "Negociación",
	"won":           "Ganada / Adjudicada",
	"lost":          "Perdida / Descartada",
}

func isValidDealStage(s string) bool {
	_, ok := dealStageNames[s]
	return ok
}

type ClientSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DealResponse struct {
	ID                 string        `json:"id"`
	ClientID           string        `json:"clientId"`
	Client             ClientSummary `json:"client"`
	BranchID           string        `json:"branchId"`
	Branch             BranchSummary `json:"branch"`
	Title              string        `json:"title"`
	ProjectID          *string       `json:"projectId"`
	Stage              string        `json:"stage"`
	Currency           string        `json:"currency"`
	EstimatedValue     int64         `json:"estimatedValue"`
	ExpectedCloseDate  *time.Time    `json:"expectedCloseDate"`
	AssignedUserID     *string       `json:"assignedUserId"`
	LostReason         *string       `json:"lostReason"`
	Notes              *string       `json:"notes"`
	VisitDate          *string       `json:"visitDate"`
	VisitPhotosCount   int           `json:"visitPhotosCount"`
	CoverSurveyPhotoID *string       `json:"coverSurveyPhotoId"`
	CreatedAt          time.Time     `json:"createdAt"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}

type KanbanStage struct {
	Key                 string         `json:"key"`
	Name                string         `json:"name"`
	Count               int            `json:"count"`
	TotalEstimatedValue int64          `json:"totalEstimatedValue"`
	Deals               []DealResponse `json:"deals"`
}

type KanbanResponse struct {
	Stages []KanbanStage `json:"stages"`
}

type ListDealsQuery struct {
	BranchID       string
	ClientID       string
	AssignedUserID string
	Stage          string
	Search         string
	Sort           string
	Order          string
	Page           int
	Limit          int
}

type ListDealsResponse struct {
	Data []DealResponse       `json:"data"`
	Meta httpx.PaginationMeta `json:"meta"`
}

type CreateDealInput struct {
	ClientID          string
	BranchID          *string
	Title             string
	Stage             *string
	Currency          *string
	EstimatedValue    *int64
	ExpectedCloseDate *time.Time
	AssignedUserID    *string
	LostReason        *string
	Notes             *string
}

type UpdateDealInput struct {
	ClientID          *string
	BranchID          *string
	Title             *string
	Stage             *string
	Currency          *string
	EstimatedValue    *int64
	ExpectedCloseDate httpx.Optional[time.Time]
	AssignedUserID    httpx.Optional[string]
	LostReason        *string
	Notes             httpx.Optional[string]
}

type ClientBranchRef struct {
	ID       string
	BranchID string
}

type DealsRepository interface {
	FindClientForTenant(ctx context.Context, clientID, tenantID string) (*ClientBranchRef, error)
	FindBranchForTenant(ctx context.Context, branchID, tenantID string) (*BranchStatus, error)
	ListDeals(ctx context.Context, tenantID string, query ListDealsQuery) (*ListDealsResponse, error)
	ListAllDealsForKanban(ctx context.Context, tenantID, branchID string) ([]DealResponse, error)
	FindDealByID(ctx context.Context, id, tenantID string) (*DealResponse, error)
	CreateDeal(ctx context.Context, tenantID string, input CreateDealInput, branchID, stage, currency string, estimatedValue int64, lostReason *string) (string, error)
	UpdateDeal(ctx context.Context, id, tenantID string, input UpdateDealInput) error
	MoveDealStage(ctx context.Context, id, tenantID, stage string, lostReason *string) error
}

type PGDealsRepository struct {
	pool *pgxpool.Pool
}

func NewPGDealsRepository(pool *pgxpool.Pool) *PGDealsRepository {
	return &PGDealsRepository{pool: pool}
}

func (r *PGDealsRepository) FindClientForTenant(ctx context.Context, clientID, tenantID string) (*ClientBranchRef, error) {
	var ref ClientBranchRef
	err := r.pool.QueryRow(ctx, `SELECT id, branch_id FROM crm_clients WHERE id = $1 AND tenant_id = $2`, clientID, tenantID).
		Scan(&ref.ID, &ref.BranchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &ref, err
}

func (r *PGDealsRepository) FindBranchForTenant(ctx context.Context, branchID, tenantID string) (*BranchStatus, error) {
	var b BranchStatus
	err := r.pool.QueryRow(ctx, `SELECT id, status FROM branches WHERE id = $1 AND tenant_id = $2`, branchID, tenantID).
		Scan(&b.ID, &b.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &b, err
}

const dealSelectSQL = `
	SELECT d.id, d.client_id, c.id, c.name, d.branch_id, b.id, b.name, b.code,
	       d.title, d.project_id, d.stage, d.currency, d.estimated_value,
	       d.expected_close_date, d.assigned_user_id, d.lost_reason, d.notes,
	       to_char(s.visit_date, 'YYYY-MM-DD'),
	       COALESCE((SELECT count(*)::int FROM crm_deal_survey_photos p WHERE p.deal_id = d.id AND p.tenant_id = d.tenant_id), 0),
	       (SELECT p.id::text FROM crm_deal_survey_photos p WHERE p.deal_id = d.id AND p.tenant_id = d.tenant_id ORDER BY p.created_at ASC LIMIT 1),
	       d.created_at, d.updated_at
	FROM crm_deals d
	INNER JOIN crm_clients c ON c.id = d.client_id
	INNER JOIN branches b ON b.id = d.branch_id
	LEFT JOIN crm_deal_surveys s ON s.deal_id = d.id AND s.tenant_id = d.tenant_id
`

func scanDeal(row pgx.Row) (DealResponse, error) {
	var d DealResponse
	err := row.Scan(
		&d.ID, &d.ClientID, &d.Client.ID, &d.Client.Name, &d.BranchID, &d.Branch.ID, &d.Branch.Name, &d.Branch.Code,
		&d.Title, &d.ProjectID, &d.Stage, &d.Currency, &d.EstimatedValue,
		&d.ExpectedCloseDate, &d.AssignedUserID, &d.LostReason, &d.Notes,
		&d.VisitDate, &d.VisitPhotosCount, &d.CoverSurveyPhotoID,
		&d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return DealResponse{}, err
	}
	d.ExpectedCloseDate = httpx.UTCPtr(d.ExpectedCloseDate)
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	return d, nil
}

func (r *PGDealsRepository) ListDeals(ctx context.Context, tenantID string, query ListDealsQuery) (*ListDealsResponse, error) {
	where := []string{"d.tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2
	addFilter := func(cond string, val any) {
		where = append(where, fmt.Sprintf(cond, argIdx))
		args = append(args, val)
		argIdx++
	}
	if query.BranchID != "" {
		addFilter("d.branch_id = $%d", query.BranchID)
	}
	if query.ClientID != "" {
		addFilter("d.client_id = $%d", query.ClientID)
	}
	if query.AssignedUserID != "" {
		addFilter("d.assigned_user_id = $%d", query.AssignedUserID)
	}
	if query.Stage != "" {
		addFilter("d.stage = $%d", query.Stage)
	}
	if query.Search != "" {
		addFilter("d.title ILIKE $%d", "%"+httpx.EscapeLike(query.Search)+"%")
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)::int FROM crm_deals d WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	sortCol := map[string]string{
		"createdAt":         "d.created_at",
		"estimatedValue":    "d.estimated_value",
		"expectedCloseDate": "d.expected_close_date",
	}[query.Sort]
	if sortCol == "" {
		sortCol = "d.created_at"
	}
	orderDir := "DESC"
	if query.Order == "asc" {
		orderDir = "ASC"
	}

	queryArgs := append(append([]any(nil), args...), query.Limit, (query.Page-1)*query.Limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		%s WHERE %s
		ORDER BY %s %s
		LIMIT $%d OFFSET $%d
	`, dealSelectSQL, whereSQL, sortCol, orderDir, argIdx, argIdx+1), queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]DealResponse, 0)
	for rows.Next() {
		d, err := scanDeal(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &ListDealsResponse{
		Data: list,
		Meta: httpx.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

func (r *PGDealsRepository) ListAllDealsForKanban(ctx context.Context, tenantID, branchID string) ([]DealResponse, error) {
	var rows pgx.Rows
	var err error
	if branchID != "" {
		rows, err = r.pool.Query(ctx, dealSelectSQL+` WHERE d.tenant_id = $1 AND d.branch_id = $2 ORDER BY d.created_at DESC`, tenantID, branchID)
	} else {
		rows, err = r.pool.Query(ctx, dealSelectSQL+` WHERE d.tenant_id = $1 ORDER BY d.created_at DESC`, tenantID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]DealResponse, 0)
	for rows.Next() {
		d, err := scanDeal(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (r *PGDealsRepository) FindDealByID(ctx context.Context, id, tenantID string) (*DealResponse, error) {
	d, err := scanDeal(r.pool.QueryRow(ctx, dealSelectSQL+` WHERE d.id = $1 AND d.tenant_id = $2`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *PGDealsRepository) CreateDeal(
	ctx context.Context,
	tenantID string,
	input CreateDealInput,
	branchID, stage, currency string,
	estimatedValue int64,
	lostReason *string,
) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO crm_deals (tenant_id, client_id, branch_id, assigned_user_id, title, stage, currency, estimated_value, expected_close_date, lost_reason, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id
	`, tenantID, input.ClientID, branchID, input.AssignedUserID, input.Title, stage, currency, estimatedValue, input.ExpectedCloseDate, lostReason, input.Notes).Scan(&id)
	return id, err
}

func (r *PGDealsRepository) UpdateDeal(ctx context.Context, id, tenantID string, input UpdateDealInput) error {
	sets := []string{"updated_at = $1"}
	args := []any{time.Now().UTC()}
	argIdx := 2
	add := func(col string, val any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}
	if input.ClientID != nil {
		add("client_id", *input.ClientID)
	}
	if input.BranchID != nil {
		add("branch_id", *input.BranchID)
	}
	if input.Title != nil {
		add("title", *input.Title)
	}
	if input.Stage != nil {
		add("stage", *input.Stage)
	}
	if input.Currency != nil {
		add("currency", *input.Currency)
	}
	if input.EstimatedValue != nil {
		add("estimated_value", *input.EstimatedValue)
	}
	if input.ExpectedCloseDate.Set {
		add("expected_close_date", input.ExpectedCloseDate.Value)
	}
	if input.AssignedUserID.Set {
		add("assigned_user_id", input.AssignedUserID.Value)
	}
	if input.LostReason != nil {
		add("lost_reason", *input.LostReason)
	}
	if input.Notes.Set {
		add("notes", input.Notes.Value)
	}

	args = append(args, id, tenantID)
	_, err := r.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE crm_deals SET %s WHERE id = $%d AND tenant_id = $%d
	`, strings.Join(sets, ", "), argIdx, argIdx+1), args...)
	return err
}

func (r *PGDealsRepository) MoveDealStage(ctx context.Context, id, tenantID, stage string, lostReason *string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE crm_deals SET stage = $1, lost_reason = $2, updated_at = $3
		WHERE id = $4 AND tenant_id = $5
	`, stage, lostReason, time.Now().UTC(), id, tenantID)
	return err
}

type DealsService struct {
	repo            DealsRepository
	defaultCurrency string
}

func NewDealsService(repo DealsRepository, defaultCurrency string) *DealsService {
	if defaultCurrency == "" {
		defaultCurrency = DefaultCurrency
	}
	return &DealsService{repo: repo, defaultCurrency: defaultCurrency}
}

func (s *DealsService) ListDeals(ctx context.Context, tenantID string, query ListDealsQuery) (*ListDealsResponse, error) {
	return s.repo.ListDeals(ctx, tenantID, query)
}

func (s *DealsService) GetDealByID(ctx context.Context, tenantID, id string) (*DealResponse, error) {
	return s.findDealOrFail(ctx, id, tenantID)
}

func (s *DealsService) CreateDeal(ctx context.Context, tenantID string, input CreateDealInput) (*DealResponse, error) {
	client, err := s.repo.FindClientForTenant(ctx, input.ClientID, tenantID)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El cliente no existe")
	}

	branchID := client.BranchID
	if input.BranchID != nil {
		branchID = *input.BranchID
	}
	branch, err := s.resolveActiveBranch(ctx, tenantID, branchID)
	if err != nil {
		return nil, err
	}

	stage := "prospecting"
	if input.Stage != nil {
		stage = *input.Stage
	}
	if err := assertLostReason(stage, input.LostReason); err != nil {
		return nil, err
	}

	currency := s.defaultCurrency
	if input.Currency != nil {
		currency = *input.Currency
	}
	var estimated int64
	if input.EstimatedValue != nil {
		estimated = *input.EstimatedValue
	}
	var lostReason *string
	if stage == "lost" {
		lostReason = input.LostReason
	}

	id, err := s.repo.CreateDeal(ctx, tenantID, input, branch.ID, stage, currency, estimated, lostReason)
	if err != nil {
		return nil, err
	}
	return s.GetDealByID(ctx, tenantID, id)
}

func (s *DealsService) UpdateDeal(ctx context.Context, tenantID, id string, input UpdateDealInput) (*DealResponse, error) {
	current, err := s.findDealOrFail(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if input.ClientID != nil {
		client, err := s.repo.FindClientForTenant(ctx, *input.ClientID, tenantID)
		if err != nil {
			return nil, err
		}
		if client == nil {
			return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El cliente no existe")
		}
	}
	if input.BranchID != nil {
		if _, err := s.resolveActiveBranch(ctx, tenantID, *input.BranchID); err != nil {
			return nil, err
		}
	}
	if input.Stage != nil {
		lr := input.LostReason
		if lr == nil {
			lr = current.LostReason
		}
		if err := assertLostReason(*input.Stage, lr); err != nil {
			return nil, err
		}
	}
	if err := s.repo.UpdateDeal(ctx, id, tenantID, input); err != nil {
		return nil, err
	}
	return s.GetDealByID(ctx, tenantID, id)
}

func (s *DealsService) MoveStage(ctx context.Context, tenantID, id, stage string, lostReason *string) (*DealResponse, error) {
	if _, err := s.findDealOrFail(ctx, id, tenantID); err != nil {
		return nil, err
	}
	if err := assertLostReason(stage, lostReason); err != nil {
		return nil, err
	}
	var lr *string
	if stage == "lost" {
		lr = lostReason
	}
	if err := s.repo.MoveDealStage(ctx, id, tenantID, stage, lr); err != nil {
		return nil, err
	}
	return s.GetDealByID(ctx, tenantID, id)
}

func (s *DealsService) Kanban(ctx context.Context, tenantID, branchID string) (*KanbanResponse, error) {
	deals, err := s.repo.ListAllDealsForKanban(ctx, tenantID, branchID)
	if err != nil {
		return nil, err
	}
	byStage := make(map[string][]DealResponse, len(DealStages))
	for _, st := range DealStages {
		byStage[st] = make([]DealResponse, 0)
	}
	for _, d := range deals {
		byStage[d.Stage] = append(byStage[d.Stage], d)
	}

	stages := make([]KanbanStage, 0, len(DealStages))
	for _, key := range DealStages {
		list := byStage[key]
		var sum int64
		for _, d := range list {
			sum += d.EstimatedValue
		}
		stages = append(stages, KanbanStage{
			Key:                 key,
			Name:                dealStageNames[key],
			Count:               len(list),
			TotalEstimatedValue: sum,
			Deals:               list,
		})
	}
	return &KanbanResponse{Stages: stages}, nil
}

func assertLostReason(stage string, lostReason *string) error {
	if stage == "lost" && (lostReason == nil || strings.TrimSpace(*lostReason) == "") {
		return httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El motivo de pérdida es obligatorio para la etapa lost")
	}
	return nil
}

func (s *DealsService) findDealOrFail(ctx context.Context, id, tenantID string) (*DealResponse, error) {
	d, err := s.repo.FindDealByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	return d, nil
}

func (s *DealsService) resolveActiveBranch(ctx context.Context, tenantID, branchID string) (*BranchStatus, error) {
	branch, err := s.repo.FindBranchForTenant(ctx, branchID, tenantID)
	if err != nil {
		return nil, err
	}
	if branch == nil {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La sucursal no existe")
	}
	if branch.Status != "active" {
		return nil, httpx.NewError(http.StatusBadRequest, "BRANCH_INACTIVE", "La sucursal está inactiva")
	}
	return branch, nil
}

type DealsHandler struct {
	service *DealsService
}

func NewDealsHandler(service *DealsService) *DealsHandler {
	return &DealsHandler{service: service}
}

func (h *DealsHandler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/crm/deals", h.listDeals)
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/crm/deals/kanban", h.kanban)
	r.With(sec.RequirePermissions("crm.deals.manage")).Post("/crm/deals", h.createDeal)
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/crm/deals/{id}", h.getDealByID)
	r.With(sec.RequirePermissions("crm.deals.manage")).Patch("/crm/deals/{id}", h.updateDeal)
	r.With(sec.RequirePermissions("crm.deals.manage")).Post("/crm/deals/{id}/stage", h.moveStage)
}

func parseOptISO8601(field string, opt httpx.Optional[string], msg string, issues *[]httpx.ValidationIssue) httpx.Optional[time.Time] {
	if !opt.Set || opt.Value == nil {
		return httpx.Optional[time.Time]{Set: opt.Set, Value: nil}
	}
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*opt.Value))
	if err != nil {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: msg})
		return httpx.Optional[time.Time]{Set: true}
	}
	u := t.UTC()
	return httpx.Optional[time.Time]{Set: true, Value: &u}
}

func (h *DealsHandler) listDeals(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue

	parseOptUUID := func(param, msg string) string {
		raw := q.Get(param)
		if raw == "" {
			return ""
		}
		id, err := httpx.ParseUUID(raw, msg)
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: param, Message: msg})
			return ""
		}
		return id
	}

	branchID := parseOptUUID("branchId", "El ID de la sucursal debe ser un UUID válido")
	clientID := parseOptUUID("clientId", "El ID del cliente debe ser un UUID válido")
	assignedUserID := parseOptUUID("assignedUserId", "El ID del responsable debe ser un UUID válido")
	stage := q.Get("stage")
	if stage != "" && !isValidDealStage(stage) {
		issues = append(issues, httpx.ValidationIssue{Path: "stage", Message: "La etapa no es válida"})
	}
	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > 100 {
		issues = append(issues, httpx.ValidationIssue{Path: "search", Message: "El término de búsqueda no puede superar 100 caracteres"})
	}
	sortField := q.Get("sort")
	if sortField == "" {
		sortField = "createdAt"
	} else if sortField != "createdAt" && sortField != "estimatedValue" && sortField != "expectedCloseDate" {
		issues = append(issues, httpx.ValidationIssue{Path: "sort", Message: "El campo de orden no es válido"})
	}
	order := q.Get("order")
	if order == "" {
		order = "desc"
	} else if order != "asc" && order != "desc" {
		issues = append(issues, httpx.ValidationIssue{Path: "order", Message: "El orden debe ser 'asc' o 'desc'"})
	}
	page, limit := parsePageLimit(r, &issues)

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ListDeals(r.Context(), authCtx.TenantID, ListDealsQuery{
		BranchID:       branchID,
		ClientID:       clientID,
		AssignedUserID: assignedUserID,
		Stage:          stage,
		Search:         search,
		Sort:           sortField,
		Order:          order,
		Page:           page,
		Limit:          limit,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *DealsHandler) kanban(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	branchID := r.URL.Query().Get("branchId")
	if branchID != "" {
		parsed, err := httpx.ParseUUID(branchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"}))
			return
		}
		branchID = parsed
	}
	res, err := h.service.Kanban(r.Context(), authCtx.TenantID, branchID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *DealsHandler) createDeal(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		ClientID          string                 `json:"clientId"`
		BranchID          *string                `json:"branchId"`
		Title             string                 `json:"title"`
		Stage             *string                `json:"stage"`
		Currency          *string                `json:"currency"`
		EstimatedValue    *int64                 `json:"estimatedValue"`
		ExpectedCloseDate httpx.Optional[string] `json:"expectedCloseDate"`
		AssignedUserID    httpx.Optional[string] `json:"assignedUserId"`
		Notes             httpx.Optional[string] `json:"notes"`
		LostReason        *string                `json:"lostReason"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	clientID, err := httpx.ParseUUID(body.ClientID, "El ID del cliente debe ser un UUID válido")
	if err != nil {
		issues = append(issues, httpx.ValidationIssue{Path: "clientId", Message: "El ID del cliente debe ser un UUID válido"})
	}
	var branchID *string
	if body.BranchID != nil {
		bid, err := httpx.ParseUUID(*body.BranchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"})
		} else {
			branchID = &bid
		}
	}
	title := strings.TrimSpace(body.Title)
	if n := utf8.RuneCountInString(title); n < 2 || n > 150 {
		issues = append(issues, httpx.ValidationIssue{Path: "title", Message: "El título debe tener entre 2 y 150 caracteres"})
	}
	if body.Stage != nil && !isValidDealStage(*body.Stage) {
		issues = append(issues, httpx.ValidationIssue{Path: "stage", Message: "La etapa no es válida"})
	}
	var currency *string
	if body.Currency != nil {
		c := strings.ToUpper(strings.TrimSpace(*body.Currency))
		if !currencyRegex.MatchString(c) {
			issues = append(issues, httpx.ValidationIssue{Path: "currency", Message: "La moneda debe ser un código ISO de 3 letras"})
		} else {
			currency = &c
		}
	}
	if body.EstimatedValue != nil && *body.EstimatedValue < 0 {
		issues = append(issues, httpx.ValidationIssue{Path: "estimatedValue", Message: "El valor estimado no puede ser negativo"})
	}
	expDate := parseOptISO8601("expectedCloseDate", body.ExpectedCloseDate, "La fecha de cierre debe ser ISO 8601 UTC", &issues)
	var assignedUserID *string
	if body.AssignedUserID.Set && body.AssignedUserID.Value != nil {
		uid, err := httpx.ParseUUID(*body.AssignedUserID.Value, "El ID del responsable debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "assignedUserId", Message: "El ID del responsable debe ser un UUID válido"})
		} else {
			assignedUserID = &uid
		}
	}
	notes := validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)
	var lostReason *string
	if body.LostReason != nil {
		lr := strings.TrimSpace(*body.LostReason)
		if n := utf8.RuneCountInString(lr); n < 5 || n > 500 {
			issues = append(issues, httpx.ValidationIssue{Path: "lostReason", Message: "El motivo de pérdida debe tener entre 5 y 500 caracteres"})
		} else {
			lostReason = &lr
		}
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateDeal(r.Context(), authCtx.TenantID, CreateDealInput{
		ClientID:          clientID,
		BranchID:          branchID,
		Title:             title,
		Stage:             body.Stage,
		Currency:          currency,
		EstimatedValue:    body.EstimatedValue,
		ExpectedCloseDate: expDate.Value,
		AssignedUserID:    assignedUserID,
		LostReason:        lostReason,
		Notes:             notes.Value,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *DealsHandler) getDealByID(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetDealByID(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *DealsHandler) updateDeal(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		ClientID          *string                `json:"clientId"`
		BranchID          *string                `json:"branchId"`
		Title             *string                `json:"title"`
		Stage             *string                `json:"stage"`
		Currency          *string                `json:"currency"`
		EstimatedValue    *int64                 `json:"estimatedValue"`
		ExpectedCloseDate httpx.Optional[string] `json:"expectedCloseDate"`
		AssignedUserID    httpx.Optional[string] `json:"assignedUserId"`
		Notes             httpx.Optional[string] `json:"notes"`
		LostReason        *string                `json:"lostReason"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.ClientID == nil && body.BranchID == nil && body.Title == nil && body.Stage == nil &&
		body.Currency == nil && body.EstimatedValue == nil && !body.ExpectedCloseDate.Set &&
		!body.AssignedUserID.Set && !body.Notes.Set && body.LostReason == nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "", Message: "Debe enviar al menos un campo para actualizar"}))
		return
	}

	var issues []httpx.ValidationIssue
	var input UpdateDealInput
	if body.ClientID != nil {
		cid, err := httpx.ParseUUID(*body.ClientID, "El ID del cliente debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "clientId", Message: "El ID del cliente debe ser un UUID válido"})
		} else {
			input.ClientID = &cid
		}
	}
	if body.BranchID != nil {
		bid, err := httpx.ParseUUID(*body.BranchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"})
		} else {
			input.BranchID = &bid
		}
	}
	if body.Title != nil {
		v := strings.TrimSpace(*body.Title)
		if n := utf8.RuneCountInString(v); n < 2 || n > 150 {
			issues = append(issues, httpx.ValidationIssue{Path: "title", Message: "El título debe tener entre 2 y 150 caracteres"})
		} else {
			input.Title = &v
		}
	}
	if body.Stage != nil {
		if !isValidDealStage(*body.Stage) {
			issues = append(issues, httpx.ValidationIssue{Path: "stage", Message: "La etapa no es válida"})
		} else {
			input.Stage = body.Stage
		}
	}
	if body.Currency != nil {
		c := strings.ToUpper(strings.TrimSpace(*body.Currency))
		if !currencyRegex.MatchString(c) {
			issues = append(issues, httpx.ValidationIssue{Path: "currency", Message: "La moneda debe ser un código ISO de 3 letras"})
		} else {
			input.Currency = &c
		}
	}
	if body.EstimatedValue != nil {
		if *body.EstimatedValue < 0 {
			issues = append(issues, httpx.ValidationIssue{Path: "estimatedValue", Message: "El valor estimado no puede ser negativo"})
		} else {
			input.EstimatedValue = body.EstimatedValue
		}
	}
	input.ExpectedCloseDate = parseOptISO8601("expectedCloseDate", body.ExpectedCloseDate, "La fecha de cierre debe ser ISO 8601 UTC", &issues)
	if body.AssignedUserID.Set {
		if body.AssignedUserID.Value == nil {
			input.AssignedUserID = httpx.Optional[string]{Set: true, Value: nil}
		} else {
			uid, err := httpx.ParseUUID(*body.AssignedUserID.Value, "El ID del responsable debe ser un UUID válido")
			if err != nil {
				issues = append(issues, httpx.ValidationIssue{Path: "assignedUserId", Message: "El ID del responsable debe ser un UUID válido"})
			} else {
				input.AssignedUserID = httpx.Optional[string]{Set: true, Value: &uid}
			}
		}
	}
	input.Notes = validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)
	if body.LostReason != nil {
		lr := strings.TrimSpace(*body.LostReason)
		if n := utf8.RuneCountInString(lr); n < 5 || n > 500 {
			issues = append(issues, httpx.ValidationIssue{Path: "lostReason", Message: "El motivo de pérdida debe tener entre 5 y 500 caracteres"})
		} else {
			input.LostReason = &lr
		}
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UpdateDeal(r.Context(), authCtx.TenantID, id, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *DealsHandler) moveStage(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Stage      string  `json:"stage"`
		LostReason *string `json:"lostReason"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	if !isValidDealStage(body.Stage) {
		issues = append(issues, httpx.ValidationIssue{Path: "stage", Message: "La etapa no es válida"})
	}
	var lostReason *string
	if body.LostReason != nil {
		lr := strings.TrimSpace(*body.LostReason)
		if n := utf8.RuneCountInString(lr); n < 5 || n > 500 {
			issues = append(issues, httpx.ValidationIssue{Path: "lostReason", Message: "El motivo de pérdida debe tener entre 5 y 500 caracteres"})
		} else {
			lostReason = &lr
		}
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.MoveStage(r.Context(), authCtx.TenantID, id, body.Stage, lostReason)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
