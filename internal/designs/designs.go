package designs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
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

// shortcut: versions stored as jsonb on design_projects; split into child tables if cross-project reporting on modules/cuttingPieces is needed later.
type DesignProjectResponse struct {
	ID              string          `json:"id"`
	LeadID          string          `json:"leadId"`
	DealID          *string         `json:"dealId,omitempty"`
	ProjectName     string          `json:"projectName"`
	ClientName      string          `json:"clientName"`
	ClientPhone     string          `json:"clientPhone"`
	ClientAddress   string          `json:"clientAddress"`
	ActiveVersionID string          `json:"activeVersionId"`
	Versions        json.RawMessage `json:"versions"`
	CreatedAt       time.Time       `json:"createdAt"`
	UpdatedAt       time.Time       `json:"updatedAt"`
}

type SaveDesignInput struct {
	ID              *string
	DealID          *string
	LeadRef         string
	ProjectName     string
	ClientName      string
	ClientPhone     string
	ClientAddress   string
	ActiveVersionID string
	Versions        json.RawMessage
}

type ListQuery struct {
	DealID string
	Search string
}

type Repository interface {
	DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error)
	DesignExistsForTenant(ctx context.Context, id, tenantID string) (bool, error)
	List(ctx context.Context, tenantID string, query ListQuery) ([]DesignProjectResponse, error)
	FindByID(ctx context.Context, id, tenantID string) (*DesignProjectResponse, error)
	Create(ctx context.Context, tenantID, userID string, input SaveDesignInput) (*DesignProjectResponse, error)
	Update(ctx context.Context, id, tenantID string, input SaveDesignInput) (*DesignProjectResponse, error)
	Delete(ctx context.Context, id, tenantID string) (bool, error)
	CreatePhoto(ctx context.Context, designID, tenantID, userID, contentType string, data []byte) (*DesignPhotoResponse, error)
	FindPhotoFile(ctx context.Context, designID, photoID, tenantID string) (*DesignPhotoFile, error)
	DeletePhoto(ctx context.Context, designID, photoID, tenantID string) (bool, error)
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

func (r *PGRepository) DesignExistsForTenant(ctx context.Context, id, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM design_projects WHERE id = $1 AND tenant_id = $2)`, id, tenantID).Scan(&exists)
	return exists, err
}

const selectCols = `id, COALESCE(deal_id::text, lead_ref, ''), deal_id::text, project_name, client_name, client_phone, client_address, active_version_id, versions, created_at, updated_at`

func scanDesign(row pgx.Row) (DesignProjectResponse, error) {
	var p DesignProjectResponse
	err := row.Scan(
		&p.ID, &p.LeadID, &p.DealID, &p.ProjectName, &p.ClientName, &p.ClientPhone, &p.ClientAddress,
		&p.ActiveVersionID, &p.Versions, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return DesignProjectResponse{}, err
	}
	if len(p.Versions) == 0 {
		p.Versions = json.RawMessage(`[]`)
	}
	p.CreatedAt = p.CreatedAt.UTC()
	p.UpdatedAt = p.UpdatedAt.UTC()
	return p, nil
}

func (r *PGRepository) List(ctx context.Context, tenantID string, query ListQuery) ([]DesignProjectResponse, error) {
	where := []string{"tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2
	if query.DealID != "" {
		where = append(where, fmt.Sprintf("deal_id = $%d", argIdx))
		args = append(args, query.DealID)
		argIdx++
	}
	if query.Search != "" {
		where = append(where, fmt.Sprintf("(project_name ILIKE $%d OR client_name ILIKE $%d OR client_address ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, "%"+httpx.EscapeLike(query.Search)+"%")
	}

	rows, err := r.pool.Query(ctx, `SELECT `+selectCols+` FROM design_projects WHERE `+strings.Join(where, " AND ")+` ORDER BY updated_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]DesignProjectResponse, 0)
	for rows.Next() {
		item, err := scanDesign(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *PGRepository) FindByID(ctx context.Context, id, tenantID string) (*DesignProjectResponse, error) {
	item, err := scanDesign(r.pool.QueryRow(ctx, `SELECT `+selectCols+` FROM design_projects WHERE id = $1 AND tenant_id = $2`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PGRepository) Create(ctx context.Context, tenantID, userID string, input SaveDesignInput) (*DesignProjectResponse, error) {
	id := uuid.NewString()
	if input.ID != nil {
		id = *input.ID
	}
	now := time.Now().UTC()
	var leadRef *string
	if input.LeadRef != "" {
		leadRef = &input.LeadRef
	}
	item, err := scanDesign(r.pool.QueryRow(ctx, `
		INSERT INTO design_projects (id, tenant_id, deal_id, lead_ref, project_name, client_name, client_phone, client_address, active_version_id, versions, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11, $12, $12)
		RETURNING `+selectCols,
		id, tenantID, input.DealID, leadRef, input.ProjectName, input.ClientName, input.ClientPhone, input.ClientAddress, input.ActiveVersionID, string(input.Versions), userID, now,
	))
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PGRepository) Update(ctx context.Context, id, tenantID string, input SaveDesignInput) (*DesignProjectResponse, error) {
	var leadRef *string
	if input.LeadRef != "" {
		leadRef = &input.LeadRef
	}
	item, err := scanDesign(r.pool.QueryRow(ctx, `
		UPDATE design_projects
		SET deal_id = COALESCE($1, deal_id),
		    lead_ref = COALESCE($2, lead_ref),
		    project_name = $3,
		    client_name = $4,
		    client_phone = $5,
		    client_address = $6,
		    active_version_id = $7,
		    versions = $8::jsonb,
		    updated_at = $9
		WHERE id = $10 AND tenant_id = $11
		RETURNING `+selectCols,
		input.DealID, leadRef, input.ProjectName, input.ClientName, input.ClientPhone, input.ClientAddress, input.ActiveVersionID, string(input.Versions), time.Now().UTC(), id, tenantID,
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
	tag, err := r.pool.Exec(ctx, `DELETE FROM design_projects WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context, tenantID string, query ListQuery) ([]DesignProjectResponse, error) {
	return s.repo.List(ctx, tenantID, query)
}

func (s *Service) Get(ctx context.Context, tenantID, id string) (*DesignProjectResponse, error) {
	item, err := s.repo.FindByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto de diseño no existe")
	}
	return item, nil
}

func (s *Service) Create(ctx context.Context, tenantID, userID string, input SaveDesignInput) (*DesignProjectResponse, error) {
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
			return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "Ya existe un proyecto de diseño con ese ID")
		}
		return nil, err
	}
	return res, nil
}

func (s *Service) Update(ctx context.Context, tenantID, id string, input SaveDesignInput) (*DesignProjectResponse, error) {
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
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto de diseño no existe")
	}
	return res, nil
}

func (s *Service) Delete(ctx context.Context, tenantID, id string) error {
	deleted, err := s.repo.Delete(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto de diseño no existe")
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
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/designs", h.list)
	r.With(sec.RequirePermissions("crm.deals.manage")).Post("/designs", h.create)
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/designs/{id}", h.get)
	r.With(sec.RequirePermissions("crm.deals.manage")).Put("/designs/{id}", h.update)
	r.With(sec.RequirePermissions("crm.deals.manage")).Delete("/designs/{id}", h.delete)
	r.With(sec.RequirePermissions("crm.deals.manage")).Post("/designs/{id}/photos", h.uploadPhoto)
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/designs/{id}/photos/{photoId}/file", h.getPhotoFile)
	r.With(sec.RequirePermissions("crm.deals.manage")).Delete("/designs/{id}/photos/{photoId}", h.deletePhoto)
}

type designPayload struct {
	ID              *string         `json:"id"`
	LeadID          string          `json:"leadId"`
	ProjectName     string          `json:"projectName"`
	ClientName      string          `json:"clientName"`
	ClientPhone     string          `json:"clientPhone"`
	ClientAddress   string          `json:"clientAddress"`
	ActiveVersionID string          `json:"activeVersionId"`
	Versions        json.RawMessage `json:"versions"`
}

func parseSaveDesignPayload(r *http.Request, allowID bool) (SaveDesignInput, error) {
	var body designPayload
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		return SaveDesignInput{}, err
	}

	var issues []httpx.ValidationIssue
	var idPtr *string
	if allowID && body.ID != nil && strings.TrimSpace(*body.ID) != "" {
		parsed, err := httpx.ParseUUID(*body.ID, "El ID del diseño debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "id", Message: "El ID del diseño debe ser un UUID válido"})
		} else {
			idPtr = &parsed
		}
	}

	projectName := strings.TrimSpace(body.ProjectName)
	if n := utf8.RuneCountInString(projectName); n < 2 || n > 180 {
		issues = append(issues, httpx.ValidationIssue{Path: "projectName", Message: "El nombre del proyecto debe tener entre 2 y 180 caracteres"})
	}
	clientName := strings.TrimSpace(body.ClientName)
	if n := utf8.RuneCountInString(clientName); n < 2 || n > 150 {
		issues = append(issues, httpx.ValidationIssue{Path: "clientName", Message: "El nombre del cliente debe tener entre 2 y 150 caracteres"})
	}

	clientPhone := strings.TrimSpace(body.ClientPhone)
	if utf8.RuneCountInString(clientPhone) > 40 {
		issues = append(issues, httpx.ValidationIssue{Path: "clientPhone", Message: "El teléfono no puede superar 40 caracteres"})
	}
	clientAddress := strings.TrimSpace(body.ClientAddress)
	if utf8.RuneCountInString(clientAddress) > 255 {
		issues = append(issues, httpx.ValidationIssue{Path: "clientAddress", Message: "La dirección no puede superar 255 caracteres"})
	}

	leadRef := strings.TrimSpace(body.LeadID)
	var dealID *string
	if parsedDeal, err := uuid.Parse(leadRef); err == nil {
		s := parsedDeal.String()
		dealID = &s
	}

	versionsRaw := body.Versions
	if len(versionsRaw) == 0 {
		versionsRaw = json.RawMessage(`[]`)
	} else {
		var arr []json.RawMessage
		if err := json.Unmarshal(versionsRaw, &arr); err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "versions", Message: "versions debe ser un arreglo JSON válido"})
		}
	}

	activeVersionID := strings.TrimSpace(body.ActiveVersionID)
	if activeVersionID == "" {
		verID := "ver_" + uuid.NewString()[:8] + "_v1"
		activeVersionID = verID
		if string(versionsRaw) == "[]" {
			nowISO := time.Now().UTC().Format(time.RFC3339Nano)
			defaultVers, _ := json.Marshal([]map[string]any{{
				"id":            verID,
				"versionNumber": 1.0,
				"status":        "draft",
				"spaces":        []any{},
				"changeLog":     "Creación inicial del proyecto de diseño.",
				"createdAt":     nowISO,
				"updatedAt":     nowISO,
			}})
			versionsRaw = defaultVers
		}
	}

	if len(issues) > 0 {
		return SaveDesignInput{}, httpx.ValidationError("Datos inválidos", issues...)
	}

	return SaveDesignInput{
		ID:              idPtr,
		DealID:          dealID,
		LeadRef:         leadRef,
		ProjectName:     projectName,
		ClientName:      clientName,
		ClientPhone:     clientPhone,
		ClientAddress:   clientAddress,
		ActiveVersionID: activeVersionID,
		Versions:        versionsRaw,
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

	list, err := h.service.List(r.Context(), authCtx.TenantID, ListQuery{DealID: dealID, Search: search})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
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
	input, err := parseSaveDesignPayload(r, true)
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
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	input, err := parseSaveDesignPayload(r, false)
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
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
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

const maxDesignPhotoBytes = 2 << 20

var allowedDesignPhotoMIME = map[string]struct{}{
	"image/jpeg": {},
	"image/png":  {},
	"image/webp": {},
}

type DesignPhotoResponse struct {
	ID          string    `json:"id"`
	DesignID    string    `json:"designId"`
	URL         string    `json:"url"`
	ContentType string    `json:"contentType"`
	FileSize    int       `json:"fileSize"`
	CreatedAt   time.Time `json:"createdAt"`
}

type DesignPhotoFile struct {
	ContentType string
	Data        []byte
}

func (r *PGRepository) CreatePhoto(ctx context.Context, designID, tenantID, userID, contentType string, data []byte) (*DesignPhotoResponse, error) {
	var p DesignPhotoResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO design_photos (tenant_id, design_id, content_type, file_size, image_data, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, design_id, content_type, file_size, created_at
	`, tenantID, designID, contentType, len(data), data, userID, time.Now().UTC()).
		Scan(&p.ID, &p.DesignID, &p.ContentType, &p.FileSize, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	p.URL = "/designs/" + designID + "/photos/" + p.ID + "/file"
	p.CreatedAt = p.CreatedAt.UTC()
	return &p, nil
}

func (r *PGRepository) FindPhotoFile(ctx context.Context, designID, photoID, tenantID string) (*DesignPhotoFile, error) {
	var f DesignPhotoFile
	err := r.pool.QueryRow(ctx, `
		SELECT content_type, image_data
		FROM design_photos
		WHERE id = $1 AND design_id = $2 AND tenant_id = $3
	`, photoID, designID, tenantID).Scan(&f.ContentType, &f.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (r *PGRepository) DeletePhoto(ctx context.Context, designID, photoID, tenantID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM design_photos
		WHERE id = $1 AND design_id = $2 AND tenant_id = $3
	`, photoID, designID, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Service) UploadPhoto(ctx context.Context, tenantID, userID, designID, contentType string, data []byte) (*DesignPhotoResponse, error) {
	exists, err := s.repo.DesignExistsForTenant(ctx, designID, tenantID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El proyecto de diseño no existe")
	}
	return s.repo.CreatePhoto(ctx, designID, tenantID, userID, contentType, data)
}

func (s *Service) GetPhotoFile(ctx context.Context, tenantID, designID, photoID string) (*DesignPhotoFile, error) {
	f, err := s.repo.FindPhotoFile(ctx, designID, photoID, tenantID)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La imagen no existe")
	}
	return f, nil
}

func (s *Service) DeletePhoto(ctx context.Context, tenantID, designID, photoID string) error {
	deleted, err := s.repo.DeletePhoto(ctx, designID, photoID, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La imagen no existe")
	}
	return nil
}

func (h *Handler) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	designID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxDesignPhotoBytes+128*1024)
	if err := r.ParseMultipartForm(maxDesignPhotoBytes + 128*1024); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen no puede superar 2 MB"}))
			return
		}
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "Solicitud multipart inválida"}))
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen es obligatoria"}))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxDesignPhotoBytes+1))
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "No se pudo leer la imagen"}))
		return
	}
	if len(data) == 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen está vacía"}))
		return
	}
	if len(data) > maxDesignPhotoBytes {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen no puede superar 2 MB"}))
		return
	}

	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	mime := http.DetectContentType(data[:sniffLen])
	if _, ok := allowedDesignPhotoMIME[mime]; !ok {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "Formato no válido; solo JPEG, PNG o WebP"}))
		return
	}

	res, err := h.service.UploadPhoto(r.Context(), authCtx.TenantID, authCtx.UserID, designID, mime, data)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) getPhotoFile(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	designID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la imagen debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	f, err := h.service.GetPhotoFile(r.Context(), authCtx.TenantID, designID, photoID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", f.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(f.Data)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(f.Data)
}

func (h *Handler) deletePhoto(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	designID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del diseño debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la imagen debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeletePhoto(r.Context(), authCtx.TenantID, designID, photoID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
