package crm

import (
	"context"
	"errors"
	"io"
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

const (
	maxSurveyPhotoBytes = 2 << 20 // 2 MB
	maxSurveyNotesRunes = 100000
	maxPhotoCaptionLen  = 255
)

var SurveyAreas = map[string]struct{}{
	"Cocina":  {},
	"Baño":    {},
	"Pisos":   {},
	"Fachada": {},
	"General": {},
}

var allowedSurveyPhotoMIME = map[string]struct{}{
	"image/jpeg": {},
	"image/png":  {},
	"image/webp": {},
}

type SurveyPhotoResponse struct {
	ID          string    `json:"id"`
	DealID      string    `json:"dealId"`
	Area        string    `json:"area"`
	Caption     *string   `json:"caption"`
	ContentType string    `json:"contentType"`
	FileSize    int       `json:"fileSize"`
	CreatedAt   time.Time `json:"createdAt"`
}

type TechnicalSurveyResponse struct {
	DealID    string                `json:"dealId"`
	VisitDate *string               `json:"visitDate"`
	Notes     *string               `json:"notes"`
	Photos    []SurveyPhotoResponse `json:"photos"`
	UpdatedAt *time.Time            `json:"updatedAt"`
}

type UpsertSurveyInput struct {
	VisitDate       httpx.Optional[string]
	Notes           httpx.Optional[string]
	MoveToSiteVisit bool
}

type UploadSurveyPhotoInput struct {
	Area        string
	Caption     *string
	ContentType string
	Data        []byte
}

type SurveyPhotoFile struct {
	ContentType string
	Data        []byte
}

type SurveysRepository interface {
	GetSurvey(ctx context.Context, dealID, tenantID string) (*TechnicalSurveyResponse, error)
	UpsertSurvey(ctx context.Context, dealID, tenantID, userID string, input UpsertSurveyInput) (*TechnicalSurveyResponse, error)
	DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error)
	CreatePhoto(ctx context.Context, dealID, tenantID, userID string, input UploadSurveyPhotoInput) (*SurveyPhotoResponse, error)
	FindPhotoFile(ctx context.Context, dealID, photoID, tenantID string) (*SurveyPhotoFile, error)
	DeletePhoto(ctx context.Context, dealID, photoID, tenantID string) (bool, error)
}

type PGSurveysRepository struct {
	pool *pgxpool.Pool
}

func NewPGSurveysRepository(pool *pgxpool.Pool) *PGSurveysRepository {
	return &PGSurveysRepository{pool: pool}
}

func (r *PGSurveysRepository) DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_deals WHERE id = $1 AND tenant_id = $2)`, dealID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGSurveysRepository) GetSurvey(ctx context.Context, dealID, tenantID string) (*TechnicalSurveyResponse, error) {
	exists, err := r.DealExistsForTenant(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}

	res := &TechnicalSurveyResponse{
		DealID: dealID,
		Photos: make([]SurveyPhotoResponse, 0),
	}

	var visitDate *string
	var notes *string
	var updatedAt time.Time
	err = r.pool.QueryRow(ctx, `
		SELECT to_char(visit_date, 'YYYY-MM-DD'), notes, updated_at
		FROM crm_deal_surveys
		WHERE deal_id = $1 AND tenant_id = $2
	`, dealID, tenantID).Scan(&visitDate, &notes, &updatedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		res.VisitDate = visitDate
		res.Notes = notes
		u := updatedAt.UTC()
		res.UpdatedAt = &u
	}

	rows, err := r.pool.Query(ctx, `
		SELECT id, deal_id, area, caption, content_type, file_size, created_at
		FROM crm_deal_survey_photos
		WHERE deal_id = $1 AND tenant_id = $2
		ORDER BY created_at ASC
	`, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var p SurveyPhotoResponse
		if err := rows.Scan(&p.ID, &p.DealID, &p.Area, &p.Caption, &p.ContentType, &p.FileSize, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.CreatedAt = p.CreatedAt.UTC()
		res.Photos = append(res.Photos, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return res, nil
}

func (r *PGSurveysRepository) UpsertSurvey(ctx context.Context, dealID, tenantID, userID string, input UpsertSurveyInput) (*TechnicalSurveyResponse, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentStage string
	err = tx.QueryRow(ctx, `SELECT stage FROM crm_deals WHERE id = $1 AND tenant_id = $2 FOR UPDATE`, dealID, tenantID).Scan(&currentStage)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var curVisitDate *string
	var curNotes *string
	err = tx.QueryRow(ctx, `
		SELECT to_char(visit_date, 'YYYY-MM-DD'), notes
		FROM crm_deal_surveys
		WHERE deal_id = $1 AND tenant_id = $2
		FOR UPDATE
	`, dealID, tenantID).Scan(&curVisitDate, &curNotes)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	nextVisitDate := curVisitDate
	if input.VisitDate.Set {
		nextVisitDate = input.VisitDate.Value
	}
	nextNotes := curNotes
	if input.Notes.Set {
		nextNotes = input.Notes.Value
	}

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		INSERT INTO crm_deal_surveys (tenant_id, deal_id, visit_date, notes, updated_by, created_at, updated_at)
		VALUES ($1, $2, $3::date, $4, $5, $6, $6)
		ON CONFLICT (deal_id) DO UPDATE
		SET visit_date = EXCLUDED.visit_date,
		    notes = EXCLUDED.notes,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = EXCLUDED.updated_at
	`, tenantID, dealID, nextVisitDate, nextNotes, userID, now); err != nil {
		return nil, err
	}

	if input.MoveToSiteVisit && currentStage == "prospecting" {
		if _, err := tx.Exec(ctx, `
			UPDATE crm_deals SET stage = 'site_visit', updated_at = $1
			WHERE id = $2 AND tenant_id = $3
		`, now, dealID, tenantID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return r.GetSurvey(ctx, dealID, tenantID)
}

func (r *PGSurveysRepository) CreatePhoto(ctx context.Context, dealID, tenantID, userID string, input UploadSurveyPhotoInput) (*SurveyPhotoResponse, error) {
	var p SurveyPhotoResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO crm_deal_survey_photos (tenant_id, deal_id, area, caption, content_type, file_size, image_data, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, deal_id, area, caption, content_type, file_size, created_at
	`, tenantID, dealID, input.Area, input.Caption, input.ContentType, len(input.Data), input.Data, userID, time.Now().UTC()).
		Scan(&p.ID, &p.DealID, &p.Area, &p.Caption, &p.ContentType, &p.FileSize, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	p.CreatedAt = p.CreatedAt.UTC()
	return &p, nil
}

func (r *PGSurveysRepository) FindPhotoFile(ctx context.Context, dealID, photoID, tenantID string) (*SurveyPhotoFile, error) {
	var f SurveyPhotoFile
	err := r.pool.QueryRow(ctx, `
		SELECT content_type, image_data
		FROM crm_deal_survey_photos
		WHERE id = $1 AND deal_id = $2 AND tenant_id = $3
	`, photoID, dealID, tenantID).Scan(&f.ContentType, &f.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (r *PGSurveysRepository) DeletePhoto(ctx context.Context, dealID, photoID, tenantID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM crm_deal_survey_photos
		WHERE id = $1 AND deal_id = $2 AND tenant_id = $3
	`, photoID, dealID, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type SurveysService struct {
	repo SurveysRepository
}

func NewSurveysService(repo SurveysRepository) *SurveysService {
	return &SurveysService{repo: repo}
}

func (s *SurveysService) GetSurvey(ctx context.Context, tenantID, dealID string) (*TechnicalSurveyResponse, error) {
	survey, err := s.repo.GetSurvey(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if survey == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	return survey, nil
}

func (s *SurveysService) UpsertSurvey(ctx context.Context, tenantID, userID, dealID string, input UpsertSurveyInput) (*TechnicalSurveyResponse, error) {
	survey, err := s.repo.UpsertSurvey(ctx, dealID, tenantID, userID, input)
	if err != nil {
		return nil, err
	}
	if survey == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	return survey, nil
}

func (s *SurveysService) UploadPhoto(ctx context.Context, tenantID, userID, dealID string, input UploadSurveyPhotoInput) (*SurveyPhotoResponse, error) {
	exists, err := s.repo.DealExistsForTenant(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	return s.repo.CreatePhoto(ctx, dealID, tenantID, userID, input)
}

func (s *SurveysService) GetPhotoFile(ctx context.Context, tenantID, dealID, photoID string) (*SurveyPhotoFile, error) {
	file, err := s.repo.FindPhotoFile(ctx, dealID, photoID, tenantID)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La fotografía no existe")
	}
	return file, nil
}

func (s *SurveysService) DeletePhoto(ctx context.Context, tenantID, dealID, photoID string) error {
	deleted, err := s.repo.DeletePhoto(ctx, dealID, photoID, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La fotografía no existe")
	}
	return nil
}

type SurveysHandler struct {
	service *SurveysService
}

func NewSurveysHandler(service *SurveysService) *SurveysHandler {
	return &SurveysHandler{service: service}
}

func (h *SurveysHandler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/crm/deals/{dealId}/survey", h.getSurvey)
	r.With(sec.RequirePermissions("crm.deals.manage")).Put("/crm/deals/{dealId}/survey", h.upsertSurvey)
	r.With(sec.RequirePermissions("crm.deals.manage")).Post("/crm/deals/{dealId}/survey/photos", h.uploadPhoto)
	r.With(sec.RequirePermissions("crm.deals.view")).Get("/crm/deals/{dealId}/survey/photos/{photoId}/file", h.getPhotoFile)
	r.With(sec.RequirePermissions("crm.deals.manage")).Delete("/crm/deals/{dealId}/survey/photos/{photoId}", h.deletePhoto)
}

func (h *SurveysHandler) getSurvey(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetSurvey(r.Context(), authCtx.TenantID, dealID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *SurveysHandler) upsertSurvey(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	var body struct {
		VisitDate       httpx.Optional[string] `json:"visitDate"`
		Notes           httpx.Optional[string] `json:"notes"`
		MoveToSiteVisit bool                   `json:"moveToSiteVisit"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	visitDate := parseOptSurveyDate("visitDate", body.VisitDate, &issues)
	notes := validateOptText("notes", body.Notes, maxSurveyNotesRunes, "Las notas del levantamiento superan el límite permitido", &issues)
	if notes.Set && notes.Value != nil && *notes.Value == "" {
		notes.Value = nil
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UpsertSurvey(r.Context(), authCtx.TenantID, authCtx.UserID, dealID, UpsertSurveyInput{
		VisitDate:       visitDate,
		Notes:           notes,
		MoveToSiteVisit: body.MoveToSiteVisit,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func parseOptSurveyDate(field string, opt httpx.Optional[string], issues *[]httpx.ValidationIssue) httpx.Optional[string] {
	if !opt.Set || opt.Value == nil {
		return opt
	}
	trimmed := strings.TrimSpace(*opt.Value)
	if trimmed == "" {
		return httpx.Optional[string]{Set: true, Value: nil}
	}
	if len(trimmed) != 10 {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: "La fecha de visita debe tener formato YYYY-MM-DD"})
		return opt
	}
	if _, err := time.Parse("2006-01-02", trimmed); err != nil {
		*issues = append(*issues, httpx.ValidationIssue{Path: field, Message: "La fecha de visita debe tener formato YYYY-MM-DD válido"})
		return opt
	}
	return httpx.Optional[string]{Set: true, Value: &trimmed}
}

func (h *SurveysHandler) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSurveyPhotoBytes+128*1024)
	if err := r.ParseMultipartForm(maxSurveyPhotoBytes + 128*1024); err != nil {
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

	var issues []httpx.ValidationIssue
	area := strings.TrimSpace(r.FormValue("area"))
	if _, ok := SurveyAreas[area]; !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "area", Message: "El área debe ser Cocina, Baño, Pisos, Fachada o General"})
	}

	var captionPtr *string
	caption := strings.TrimSpace(r.FormValue("caption"))
	if caption != "" {
		if utf8.RuneCountInString(caption) > maxPhotoCaptionLen {
			issues = append(issues, httpx.ValidationIssue{Path: "caption", Message: "La descripción de la foto no puede superar 255 caracteres"})
		} else {
			captionPtr = &caption
		}
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		issues = append(issues, httpx.ValidationIssue{Path: "file", Message: "La fotografía es obligatoria"})
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxSurveyPhotoBytes+1))
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "No se pudo leer la fotografía"}))
		return
	}
	if len(data) == 0 {
		issues = append(issues, httpx.ValidationIssue{Path: "file", Message: "La fotografía está vacía"})
	} else if len(data) > maxSurveyPhotoBytes {
		issues = append(issues, httpx.ValidationIssue{Path: "file", Message: "La imagen no puede superar 2 MB"})
	}

	var detectedMIME string
	if len(data) > 0 && len(data) <= maxSurveyPhotoBytes {
		sniffLen := len(data)
		if sniffLen > 512 {
			sniffLen = 512
		}
		detectedMIME = http.DetectContentType(data[:sniffLen])
		if _, ok := allowedSurveyPhotoMIME[detectedMIME]; !ok {
			issues = append(issues, httpx.ValidationIssue{Path: "file", Message: "Formato de imagen no válido; solo se permite JPEG, PNG o WebP"})
		}
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UploadPhoto(r.Context(), authCtx.TenantID, authCtx.UserID, dealID, UploadSurveyPhotoInput{
		Area:        area,
		Caption:     captionPtr,
		ContentType: detectedMIME,
		Data:        data,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *SurveysHandler) getPhotoFile(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la fotografía debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	file, err := h.service.GetPhotoFile(r.Context(), authCtx.TenantID, dealID, photoID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}

func (h *SurveysHandler) deletePhoto(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la fotografía debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	if err := h.service.DeletePhoto(r.Context(), authCtx.TenantID, dealID, photoID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
