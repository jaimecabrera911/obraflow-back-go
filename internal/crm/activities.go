package crm

import (
	"context"
	"errors"
	"fmt"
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

var ActivityTypes = map[string]struct{}{
	"call": {}, "meeting": {}, "site_visit": {}, "email": {}, "note": {},
}

func requiresScheduledAt(activityType string) bool {
	return activityType == "call" || activityType == "meeting" || activityType == "site_visit"
}

type ActivityResponse struct {
	ID          string     `json:"id"`
	ClientID    *string    `json:"clientId"`
	DealID      *string    `json:"dealId"`
	UserID      *string    `json:"userId"`
	Type        string     `json:"type"`
	Title       string     `json:"title"`
	Description *string    `json:"description"`
	ScheduledAt *time.Time `json:"scheduledAt"`
	CompletedAt *time.Time `json:"completedAt"`
	ResultNotes *string    `json:"resultNotes"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type ListActivitiesQuery struct {
	DealID   string
	ClientID string
	UserID   string
	Type     string
	Status   string
	Page     int
	Limit    int
}

type ListActivitiesResponse struct {
	Data []ActivityResponse   `json:"data"`
	Meta httpx.PaginationMeta `json:"meta"`
}

type CreateActivityInput struct {
	DealID      *string
	ClientID    *string
	Type        string
	Title       string
	Description *string
	ScheduledAt *time.Time
}

type DealClientRef struct {
	ID       string
	ClientID string
}

type ActivitiesRepository interface {
	FindClientForTenant(ctx context.Context, clientID, tenantID string) (bool, error)
	FindDealForTenant(ctx context.Context, dealID, tenantID string) (*DealClientRef, error)
	ListActivities(ctx context.Context, tenantID string, query ListActivitiesQuery) (*ListActivitiesResponse, error)
	FindActivityByID(ctx context.Context, id, tenantID string) (*ActivityResponse, error)
	CreateActivity(ctx context.Context, tenantID, userID string, input CreateActivityInput) (*ActivityResponse, error)
	CompleteActivity(ctx context.Context, id, tenantID string, resultNotes *string) (*ActivityResponse, error)
	DeleteActivity(ctx context.Context, id, tenantID string) (bool, error)
}

type PGActivitiesRepository struct {
	pool *pgxpool.Pool
}

func NewPGActivitiesRepository(pool *pgxpool.Pool) *PGActivitiesRepository {
	return &PGActivitiesRepository{pool: pool}
}

func (r *PGActivitiesRepository) FindClientForTenant(ctx context.Context, clientID, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_clients WHERE id = $1 AND tenant_id = $2)`, clientID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGActivitiesRepository) FindDealForTenant(ctx context.Context, dealID, tenantID string) (*DealClientRef, error) {
	var ref DealClientRef
	err := r.pool.QueryRow(ctx, `SELECT id, client_id FROM crm_deals WHERE id = $1 AND tenant_id = $2`, dealID, tenantID).Scan(&ref.ID, &ref.ClientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &ref, err
}

const activityColumns = `id, client_id, deal_id, user_id, type, title, description, scheduled_at, completed_at, result_notes, created_at, updated_at`

func scanActivity(row pgx.Row) (ActivityResponse, error) {
	var a ActivityResponse
	err := row.Scan(
		&a.ID, &a.ClientID, &a.DealID, &a.UserID, &a.Type, &a.Title,
		&a.Description, &a.ScheduledAt, &a.CompletedAt, &a.ResultNotes,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return ActivityResponse{}, err
	}
	a.ScheduledAt = httpx.UTCPtr(a.ScheduledAt)
	a.CompletedAt = httpx.UTCPtr(a.CompletedAt)
	a.CreatedAt = a.CreatedAt.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	return a, nil
}

func (r *PGActivitiesRepository) ListActivities(ctx context.Context, tenantID string, query ListActivitiesQuery) (*ListActivitiesResponse, error) {
	where := []string{"tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2
	addFilter := func(cond string, val any) {
		where = append(where, fmt.Sprintf(cond, argIdx))
		args = append(args, val)
		argIdx++
	}
	if query.DealID != "" {
		addFilter("deal_id = $%d", query.DealID)
	}
	if query.ClientID != "" {
		addFilter("client_id = $%d", query.ClientID)
	}
	if query.UserID != "" {
		addFilter("user_id = $%d", query.UserID)
	}
	if query.Type != "" {
		addFilter("type = $%d", query.Type)
	}
	if query.Status == "pending" {
		where = append(where, "completed_at IS NULL")
	} else if query.Status == "completed" {
		where = append(where, "completed_at IS NOT NULL")
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)::int FROM crm_activities WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	queryArgs := append(append([]any(nil), args...), query.Limit, (query.Page-1)*query.Limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT %s FROM crm_activities
		WHERE %s
		ORDER BY scheduled_at ASC, created_at DESC
		LIMIT $%d OFFSET $%d
	`, activityColumns, whereSQL, argIdx, argIdx+1), queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]ActivityResponse, 0)
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &ListActivitiesResponse{
		Data: list,
		Meta: httpx.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

func (r *PGActivitiesRepository) FindActivityByID(ctx context.Context, id, tenantID string) (*ActivityResponse, error) {
	a, err := scanActivity(r.pool.QueryRow(ctx, `SELECT `+activityColumns+` FROM crm_activities WHERE id = $1 AND tenant_id = $2`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *PGActivitiesRepository) CreateActivity(ctx context.Context, tenantID, userID string, input CreateActivityInput) (*ActivityResponse, error) {
	a, err := scanActivity(r.pool.QueryRow(ctx, `
		INSERT INTO crm_activities (tenant_id, user_id, client_id, deal_id, type, title, description, scheduled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+activityColumns,
		tenantID, userID, input.ClientID, input.DealID, input.Type, input.Title, input.Description, input.ScheduledAt,
	))
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *PGActivitiesRepository) CompleteActivity(ctx context.Context, id, tenantID string, resultNotes *string) (*ActivityResponse, error) {
	now := time.Now().UTC()
	a, err := scanActivity(r.pool.QueryRow(ctx, `
		UPDATE crm_activities SET completed_at = $1, result_notes = $2, updated_at = $1
		WHERE id = $3 AND tenant_id = $4
		RETURNING `+activityColumns,
		now, resultNotes, id, tenantID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *PGActivitiesRepository) DeleteActivity(ctx context.Context, id, tenantID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM crm_activities WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type ActivitiesService struct {
	repo ActivitiesRepository
}

func NewActivitiesService(repo ActivitiesRepository) *ActivitiesService {
	return &ActivitiesService{repo: repo}
}

func (s *ActivitiesService) ListActivities(ctx context.Context, tenantID string, query ListActivitiesQuery) (*ListActivitiesResponse, error) {
	return s.repo.ListActivities(ctx, tenantID, query)
}

func (s *ActivitiesService) CreateActivity(ctx context.Context, tenantID, userID string, input CreateActivityInput) (*ActivityResponse, error) {
	clientID := input.ClientID
	if input.DealID != nil {
		deal, err := s.repo.FindDealForTenant(ctx, *input.DealID, tenantID)
		if err != nil {
			return nil, err
		}
		if deal == nil {
			return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
		}
		if clientID == nil {
			cid := deal.ClientID
			clientID = &cid
		}
	}
	if clientID != nil {
		ok, err := s.repo.FindClientForTenant(ctx, *clientID, tenantID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El cliente no existe")
		}
	}
	input.ClientID = clientID
	return s.repo.CreateActivity(ctx, tenantID, userID, input)
}

func (s *ActivitiesService) CompleteActivity(ctx context.Context, tenantID, id string, resultNotes *string) (*ActivityResponse, error) {
	current, err := s.repo.FindActivityByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La actividad no existe")
	}
	if current.CompletedAt != nil {
		return nil, httpx.NewError(http.StatusConflict, "ACTIVITY_ALREADY_COMPLETED", "La actividad ya está completada")
	}
	updated, err := s.repo.CompleteActivity(ctx, id, tenantID, resultNotes)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La actividad no existe")
	}
	return updated, nil
}

func (s *ActivitiesService) DeleteActivity(ctx context.Context, tenantID, id string) error {
	deleted, err := s.repo.DeleteActivity(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La actividad no existe")
	}
	return nil
}

type ActivitiesHandler struct {
	service *ActivitiesService
}

func NewActivitiesHandler(service *ActivitiesService) *ActivitiesHandler {
	return &ActivitiesHandler{service: service}
}

func (h *ActivitiesHandler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("crm.activities.view")).Get("/crm/activities", h.listActivities)
	r.With(sec.RequirePermissions("crm.activities.manage")).Post("/crm/activities", h.createActivity)
	r.With(sec.RequirePermissions("crm.activities.manage")).Post("/crm/activities/{id}/complete", h.completeActivity)
	r.With(sec.RequirePermissions("crm.activities.manage")).Delete("/crm/activities/{id}", h.deleteActivity)
}

func (h *ActivitiesHandler) listActivities(w http.ResponseWriter, r *http.Request) {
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

	dealID := parseOptUUID("dealId", "El ID del trato debe ser un UUID válido")
	clientID := parseOptUUID("clientId", "El ID del cliente debe ser un UUID válido")
	userID := parseOptUUID("userId", "El ID del usuario debe ser un UUID válido")
	actType := q.Get("type")
	if actType != "" {
		if _, ok := ActivityTypes[actType]; !ok {
			issues = append(issues, httpx.ValidationIssue{Path: "type", Message: "El tipo de actividad no es válido"})
		}
	}
	status := q.Get("status")
	if status != "" && status != "pending" && status != "completed" {
		issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "El estado debe ser 'pending' o 'completed'"})
	}
	page, limit := parsePageLimit(r, &issues)
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ListActivities(r.Context(), authCtx.TenantID, ListActivitiesQuery{
		DealID:   dealID,
		ClientID: clientID,
		UserID:   userID,
		Type:     actType,
		Status:   status,
		Page:     page,
		Limit:    limit,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *ActivitiesHandler) createActivity(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		DealID      *string                `json:"dealId"`
		ClientID    *string                `json:"clientId"`
		Type        string                 `json:"type"`
		Title       string                 `json:"title"`
		Description httpx.Optional[string] `json:"description"`
		ScheduledAt httpx.Optional[string] `json:"scheduledAt"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	var dealID, clientID *string
	if body.DealID != nil {
		id, err := httpx.ParseUUID(*body.DealID, "El ID del trato debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "dealId", Message: "El ID del trato debe ser un UUID válido"})
		} else {
			dealID = &id
		}
	}
	if body.ClientID != nil {
		id, err := httpx.ParseUUID(*body.ClientID, "El ID del cliente debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "clientId", Message: "El ID del cliente debe ser un UUID válido"})
		} else {
			clientID = &id
		}
	}
	if _, ok := ActivityTypes[body.Type]; !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "type", Message: "El tipo de actividad no es válido"})
	}
	title := strings.TrimSpace(body.Title)
	if n := utf8.RuneCountInString(title); n < 2 || n > 120 {
		issues = append(issues, httpx.ValidationIssue{Path: "title", Message: "El título debe tener entre 2 y 120 caracteres"})
	}
	desc := validateOptText("description", body.Description, 5000, "La descripción no puede superar 5000 caracteres", &issues)
	sched := parseOptISO8601("scheduledAt", body.ScheduledAt, "La fecha programada debe ser ISO 8601 UTC", &issues)

	if requiresScheduledAt(body.Type) && sched.Value == nil {
		issues = append(issues, httpx.ValidationIssue{Path: "scheduledAt", Message: "La fecha programada es obligatoria para llamadas, reuniones y visitas"})
	}
	if body.DealID == nil && body.ClientID == nil {
		issues = append(issues, httpx.ValidationIssue{Path: "clientId", Message: "La actividad debe vincularse a un cliente o a un trato"})
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateActivity(r.Context(), authCtx.TenantID, authCtx.UserID, CreateActivityInput{
		DealID:      dealID,
		ClientID:    clientID,
		Type:        body.Type,
		Title:       title,
		Description: desc.Value,
		ScheduledAt: sched.Value,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *ActivitiesHandler) completeActivity(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la actividad debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		ResultNotes httpx.Optional[string] `json:"resultNotes"`
	}
	if err := httpx.DecodeOptionalJSON(r, &body); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	notes := validateOptText("resultNotes", body.ResultNotes, 2000, "Las notas de resultado no pueden superar 2000 caracteres", &issues)
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CompleteActivity(r.Context(), authCtx.TenantID, id, notes.Value)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *ActivitiesHandler) deleteActivity(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la actividad debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteActivity(r.Context(), authCtx.TenantID, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
