package dailylogs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

// PhotoResponse describe una foto de avance de bitácora almacenada en el servidor.
// URL es una ruta protegida por JWT (o pública en el portal del cliente).
type PhotoResponse struct {
	ID        string    `json:"id"`
	LogID     string    `json:"logId"`
	URL       string    `json:"url"`
	Caption   string    `json:"caption"`
	CreatedAt time.Time `json:"createdAt"`
}

// DailyLogResponse es una entrada de bitácora diaria de obra.
type DailyLogResponse struct {
	ID              string          `json:"id"`
	ProjectID       string          `json:"projectId"`
	Date            string          `json:"date"`
	Weather         string          `json:"weather"`
	OfficialsCount  int             `json:"officialsCount"`
	HelpersCount    int             `json:"helpersCount"`
	TotalWorkers    int             `json:"totalWorkers"`
	DowntimeHours   float64         `json:"downtimeHours"`
	DowntimeReason  string          `json:"downtimeReason"`
	Notes           string          `json:"notes"`
	VisibleToClient bool            `json:"visibleToClient"`
	AuthorName      string          `json:"authorName"`
	AuthorRole      string          `json:"authorRole"`
	Photos          []PhotoResponse `json:"photos"`
	CreatedAt       time.Time       `json:"createdAt"`
}

type PhotoFile struct {
	ContentType string
	Data        []byte
}

// SaveDailyLogInput es el payload de creación/edición de una entrada.
type SaveDailyLogInput struct {
	Date            string  `json:"date"`
	Weather         string  `json:"weather"`
	OfficialsCount  int     `json:"officialsCount"`
	HelpersCount    int     `json:"helpersCount"`
	DowntimeHours   float64 `json:"downtimeHours"`
	DowntimeReason  string  `json:"downtimeReason"`
	Notes           string  `json:"notes"`
	VisibleToClient *bool   `json:"visibleToClient"`
	AuthorName      string  `json:"authorName"`
	AuthorRole      string  `json:"authorRole"`
}

type Repository interface {
	ProjectExists(ctx context.Context, tenantID, projectID string) (bool, error)
	LogExists(ctx context.Context, tenantID, projectID, logID string) (bool, error)
	List(ctx context.Context, tenantID, projectID string) ([]DailyLogResponse, error)
	ListPublic(ctx context.Context, projectID string) ([]DailyLogResponse, error)
	Create(ctx context.Context, tenantID, projectID, userID string, input SaveDailyLogInput) (*DailyLogResponse, error)
	Update(ctx context.Context, tenantID, projectID, logID string, input SaveDailyLogInput) (*DailyLogResponse, error)
	Delete(ctx context.Context, tenantID, projectID, logID string) (bool, error)
	CreatePhoto(ctx context.Context, tenantID, projectID, logID, caption, contentType string, data []byte) (*PhotoResponse, error)
	FindPhotoFile(ctx context.Context, tenantID, projectID, logID, photoID string) (*PhotoFile, error)
	FindPublicPhotoFile(ctx context.Context, projectID, logID, photoID string) (*PhotoFile, error)
}

const maxDailyLogPhotoBytes = 2 << 20

var allowedDailyLogPhotoMIME = map[string]struct{}{
	"image/jpeg": {},
	"image/png":  {},
	"image/webp": {},
}

var validWeather = map[string]struct{}{
	"sunny":  {},
	"rainy":  {},
	"cloudy": {},
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context, tenantID, projectID string) ([]DailyLogResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}
	return s.repo.List(ctx, tenantID, projectID)
}

func (s *Service) ListPublic(ctx context.Context, projectID string) ([]DailyLogResponse, error) {
	return s.repo.ListPublic(ctx, projectID)
}

func normalizeDailyLogInput(input SaveDailyLogInput) (SaveDailyLogInput, error) {
	input.Date = strings.TrimSpace(input.Date)
	input.DowntimeReason = strings.TrimSpace(input.DowntimeReason)
	input.Notes = strings.TrimSpace(input.Notes)
	input.AuthorName = strings.TrimSpace(input.AuthorName)
	input.AuthorRole = strings.TrimSpace(input.AuthorRole)

	if input.Date == "" {
		input.Date = time.Now().UTC().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", input.Date); err != nil {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La fecha de la bitácora no es válida")
	}
	if _, ok := validWeather[input.Weather]; !ok {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La condición climática no es válida")
	}
	if input.OfficialsCount < 0 || input.HelpersCount < 0 {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El conteo de personal no puede ser negativo")
	}
	if input.DowntimeHours < 0 {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "Las horas de paro no pueden ser negativas")
	}
	if input.Notes == "" {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "Las notas de la jornada son obligatorias")
	}
	if input.AuthorName == "" {
		input.AuthorName = "Usuario"
	}
	if input.AuthorRole == "" {
		input.AuthorRole = "Obra"
	}
	if input.Weather != "rainy" {
		input.DowntimeHours = 0
		input.DowntimeReason = ""
	}
	return input, nil
}

func (s *Service) Create(ctx context.Context, tenantID, projectID, userID string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}
	normalized, err := normalizeDailyLogInput(input)
	if err != nil {
		return nil, err
	}
	return s.repo.Create(ctx, tenantID, projectID, userID, normalized)
}

func (s *Service) Update(ctx context.Context, tenantID, projectID, logID string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	normalized, err := normalizeDailyLogInput(input)
	if err != nil {
		return nil, err
	}
	updated, err := s.repo.Update(ctx, tenantID, projectID, logID, normalized)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Entrada de bitácora no encontrada")
	}
	return updated, nil
}

func (s *Service) Delete(ctx context.Context, tenantID, projectID, logID string) error {
	deleted, err := s.repo.Delete(ctx, tenantID, projectID, logID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Entrada de bitácora no encontrada")
	}
	return nil
}

func (s *Service) UploadPhoto(ctx context.Context, tenantID, projectID, logID, contentType, caption string, data []byte) (*PhotoResponse, error) {
	exists, err := s.repo.LogExists(ctx, tenantID, projectID, logID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Entrada de bitácora no encontrada")
	}
	return s.repo.CreatePhoto(ctx, tenantID, projectID, logID, strings.TrimSpace(caption), contentType, data)
}

func (s *Service) GetPhotoFile(ctx context.Context, tenantID, projectID, logID, photoID string) (*PhotoFile, error) {
	file, err := s.repo.FindPhotoFile(ctx, tenantID, projectID, logID, photoID)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La foto no existe")
	}
	return file, nil
}

func (s *Service) GetPublicPhotoFile(ctx context.Context, projectID, logID, photoID string) (*PhotoFile, error) {
	file, err := s.repo.FindPublicPhotoFile(ctx, projectID, logID, photoID)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La foto no existe")
	}
	return file, nil
}

// PGRepository implementa Repository sobre PostgreSQL.
type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) ProjectExists(ctx context.Context, tenantID, projectID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND tenant_id = $2)
	`, projectID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGRepository) LogExists(ctx context.Context, tenantID, projectID, logID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM project_daily_logs
			WHERE id = $1 AND project_id = $2 AND tenant_id = $3
		)
	`, logID, projectID, tenantID).Scan(&exists)
	return exists, err
}

const dailyLogSelect = `
	SELECT id, project_id, to_char(log_date, 'YYYY-MM-DD'), weather,
	       officials_count, helpers_count, downtime_hours, downtime_reason,
	       notes, visible_to_client, author_name, author_role, created_at
	FROM project_daily_logs
`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDailyLog(row rowScanner) (DailyLogResponse, error) {
	var log DailyLogResponse
	err := row.Scan(
		&log.ID, &log.ProjectID, &log.Date, &log.Weather,
		&log.OfficialsCount, &log.HelpersCount, &log.DowntimeHours, &log.DowntimeReason,
		&log.Notes, &log.VisibleToClient, &log.AuthorName, &log.AuthorRole, &log.CreatedAt,
	)
	if err != nil {
		return log, err
	}
	log.TotalWorkers = log.OfficialsCount + log.HelpersCount
	log.Photos = []PhotoResponse{}
	log.CreatedAt = log.CreatedAt.UTC()
	return log, nil
}

func (r *PGRepository) List(ctx context.Context, tenantID, projectID string) ([]DailyLogResponse, error) {
	rows, err := r.pool.Query(ctx, dailyLogSelect+`
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY log_date DESC, created_at DESC
	`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]DailyLogResponse, 0)
	for rows.Next() {
		log, err := scanDailyLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.loadPhotos(ctx, tenantID, projectID, logs, false); err != nil {
		return nil, err
	}
	return logs, nil
}

func (r *PGRepository) ListPublic(ctx context.Context, projectID string) ([]DailyLogResponse, error) {
	rows, err := r.pool.Query(ctx, dailyLogSelect+`
		WHERE project_id = $1 AND visible_to_client = true
		ORDER BY log_date DESC, created_at DESC
	`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]DailyLogResponse, 0)
	for rows.Next() {
		log, err := scanDailyLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.loadPhotos(ctx, "", projectID, logs, true); err != nil {
		return nil, err
	}
	return logs, nil
}

func (r *PGRepository) loadPhotos(ctx context.Context, tenantID, projectID string, logs []DailyLogResponse, public bool) error {
	if len(logs) == 0 {
		return nil
	}

	var rows pgx.Rows
	var err error
	if public {
		rows, err = r.pool.Query(ctx, `
			SELECT id, log_id, caption, created_at
			FROM project_daily_log_photos
			WHERE project_id = $1
			ORDER BY created_at ASC
		`, projectID)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT id, log_id, caption, created_at
			FROM project_daily_log_photos
			WHERE tenant_id = $1 AND project_id = $2
			ORDER BY created_at ASC
		`, tenantID, projectID)
	}
	if err != nil {
		return err
	}
	defer rows.Close()

	byLog := make(map[string]int, len(logs))
	for index := range logs {
		byLog[logs[index].ID] = index
	}

	prefix := "/crm/projects/" + projectID
	if public {
		prefix = "/public/projects/" + projectID
	}

	for rows.Next() {
		var photo PhotoResponse
		if err := rows.Scan(&photo.ID, &photo.LogID, &photo.Caption, &photo.CreatedAt); err != nil {
			return err
		}
		photo.CreatedAt = photo.CreatedAt.UTC()
		photo.URL = prefix + "/daily-logs/" + photo.LogID + "/photos/" + photo.ID + "/file"
		if index, ok := byLog[photo.LogID]; ok {
			logs[index].Photos = append(logs[index].Photos, photo)
		}
	}
	return rows.Err()
}

func (r *PGRepository) Create(ctx context.Context, tenantID, projectID, userID string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	visible := false
	if input.VisibleToClient != nil {
		visible = *input.VisibleToClient
	}
	log, err := scanDailyLog(r.pool.QueryRow(ctx, `
		INSERT INTO project_daily_logs (
			tenant_id, project_id, log_date, weather,
			officials_count, helpers_count, downtime_hours, downtime_reason,
			notes, visible_to_client, author_name, author_role,
			created_by, created_at, updated_at
		) VALUES ($1, $2, $3::date, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now(), now())
		RETURNING id, project_id, to_char(log_date, 'YYYY-MM-DD'), weather,
		          officials_count, helpers_count, downtime_hours, downtime_reason,
		          notes, visible_to_client, author_name, author_role, created_at
	`, tenantID, projectID, input.Date, input.Weather,
		input.OfficialsCount, input.HelpersCount, input.DowntimeHours, input.DowntimeReason,
		input.Notes, visible, input.AuthorName, input.AuthorRole, userID))
	if err != nil {
		return nil, err
	}
	return &log, nil
}

func (r *PGRepository) Update(ctx context.Context, tenantID, projectID, logID string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	visible := false
	if input.VisibleToClient != nil {
		visible = *input.VisibleToClient
	}
	log, err := scanDailyLog(r.pool.QueryRow(ctx, `
		UPDATE project_daily_logs
		SET log_date = $4::date, weather = $5,
		    officials_count = $6, helpers_count = $7,
		    downtime_hours = $8, downtime_reason = $9,
		    notes = $10, visible_to_client = $11, updated_at = now()
		WHERE id = $1 AND project_id = $2 AND tenant_id = $3
		RETURNING id, project_id, to_char(log_date, 'YYYY-MM-DD'), weather,
		          officials_count, helpers_count, downtime_hours, downtime_reason,
		          notes, visible_to_client, author_name, author_role, created_at
	`, logID, projectID, tenantID, input.Date, input.Weather,
		input.OfficialsCount, input.HelpersCount, input.DowntimeHours, input.DowntimeReason,
		input.Notes, visible))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &log, nil
}

func (r *PGRepository) Delete(ctx context.Context, tenantID, projectID, logID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM project_daily_logs
		WHERE id = $1 AND project_id = $2 AND tenant_id = $3
	`, logID, projectID, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (r *PGRepository) CreatePhoto(ctx context.Context, tenantID, projectID, logID, caption, contentType string, data []byte) (*PhotoResponse, error) {
	var photo PhotoResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_daily_log_photos (
			tenant_id, project_id, log_id, caption, content_type, file_size, image_data, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		RETURNING id, log_id, caption, created_at
	`, tenantID, projectID, logID, caption, contentType, len(data), data).
		Scan(&photo.ID, &photo.LogID, &photo.Caption, &photo.CreatedAt)
	if err != nil {
		return nil, err
	}
	photo.CreatedAt = photo.CreatedAt.UTC()
	photo.URL = "/crm/projects/" + projectID + "/daily-logs/" + logID + "/photos/" + photo.ID + "/file"
	return &photo, nil
}

func (r *PGRepository) FindPhotoFile(ctx context.Context, tenantID, projectID, logID, photoID string) (*PhotoFile, error) {
	var file PhotoFile
	err := r.pool.QueryRow(ctx, `
		SELECT content_type, image_data
		FROM project_daily_log_photos
		WHERE id = $1 AND log_id = $2 AND project_id = $3 AND tenant_id = $4
	`, photoID, logID, projectID, tenantID).Scan(&file.ContentType, &file.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &file, nil
}

func (r *PGRepository) FindPublicPhotoFile(ctx context.Context, projectID, logID, photoID string) (*PhotoFile, error) {
	var file PhotoFile
	err := r.pool.QueryRow(ctx, `
		SELECT p.content_type, p.image_data
		FROM project_daily_log_photos p
		JOIN project_daily_logs l ON l.id = p.log_id
		WHERE p.id = $1 AND p.log_id = $2 AND p.project_id = $3
		  AND l.visible_to_client = true
	`, photoID, logID, projectID).Scan(&file.ContentType, &file.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// Handler expone la API HTTP de bitácoras de obra.
type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("projects.view")).Get("/crm/projects/{id}/daily-logs", h.list)
	r.With(sec.RequirePermissions("projects.view")).Post("/crm/projects/{id}/daily-logs", h.create)
	r.With(sec.RequirePermissions("projects.view")).Put("/crm/projects/{id}/daily-logs/{logId}", h.update)
	r.With(sec.RequirePermissions("projects.create")).Delete("/crm/projects/{id}/daily-logs/{logId}", h.delete)
	r.With(sec.RequirePermissions("projects.view")).Post("/crm/projects/{id}/daily-logs/{logId}/photos", h.uploadPhoto)
	r.With(sec.RequirePermissions("projects.view")).Get("/crm/projects/{id}/daily-logs/{logId}/photos/{photoId}/file", h.getPhotoFile)

	r.Get("/public/projects/{id}/daily-logs", h.listPublic)
	r.Get("/public/projects/{id}/daily-logs/{logId}/photos/{photoId}/file", h.getPublicPhotoFile)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	items, err := h.service.List(r.Context(), authCtx.TenantID, projectID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) listPublic(w http.ResponseWriter, r *http.Request) {
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	items, err := h.service.ListPublic(r.Context(), projectID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body SaveDailyLogInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.Create(r.Context(), authCtx.TenantID, projectID, authCtx.UserID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	logID, err := httpx.ParseUUID(chi.URLParam(r, "logId"), "El ID de la bitácora debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body SaveDailyLogInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.Update(r.Context(), authCtx.TenantID, projectID, logID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	logID, err := httpx.ParseUUID(chi.URLParam(r, "logId"), "El ID de la bitácora debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), authCtx.TenantID, projectID, logID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}

func (h *Handler) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	logID, err := httpx.ParseUUID(chi.URLParam(r, "logId"), "El ID de la bitácora debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxDailyLogPhotoBytes+256*1024)
	if err := r.ParseMultipartForm(maxDailyLogPhotoBytes + 256*1024); err != nil {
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

	data, err := io.ReadAll(io.LimitReader(file, maxDailyLogPhotoBytes+1))
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "No se pudo leer la imagen"}))
		return
	}
	if len(data) == 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen está vacía"}))
		return
	}
	if len(data) > maxDailyLogPhotoBytes {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen no puede superar 2 MB"}))
		return
	}

	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	mime := http.DetectContentType(data[:sniffLen])
	if _, ok := allowedDailyLogPhotoMIME[mime]; !ok {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "Formato no válido; solo JPEG, PNG o WebP"}))
		return
	}

	caption := strings.TrimSpace(r.FormValue("caption"))
	res, err := h.service.UploadPhoto(r.Context(), authCtx.TenantID, projectID, logID, mime, caption, data)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) getPhotoFile(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	logID, err := httpx.ParseUUID(chi.URLParam(r, "logId"), "El ID de la bitácora debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la foto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	file, err := h.service.GetPhotoFile(r.Context(), authCtx.TenantID, projectID, logID, photoID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	writePhotoFile(w, file)
}

func (h *Handler) getPublicPhotoFile(w http.ResponseWriter, r *http.Request) {
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	logID, err := httpx.ParseUUID(chi.URLParam(r, "logId"), "El ID de la bitácora debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	photoID, err := httpx.ParseUUID(chi.URLParam(r, "photoId"), "El ID de la foto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	file, err := h.service.GetPublicPhotoFile(r.Context(), projectID, logID, photoID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	writePhotoFile(w, file)
}

func writePhotoFile(w http.ResponseWriter, file *PhotoFile) {
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}
