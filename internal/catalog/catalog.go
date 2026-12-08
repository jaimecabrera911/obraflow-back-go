package catalog

import (
	"context"
	"errors"
	"fmt"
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

var validCategories = map[string]struct{}{
	"material":    {},
	"labor":       {},
	"subcontract": {},
	"equipment":   {},
}

type CatalogItemResponse struct {
	ID                string    `json:"id"`
	Code              *string   `json:"code,omitempty"`
	Name              string    `json:"name"`
	Category          string    `json:"category"`
	Unit              string    `json:"unit"`
	UnitCost          int64     `json:"unitCost"`
	SuggestedSupplier *string   `json:"suggestedSupplier,omitempty"`
	Notes             *string   `json:"notes,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type SaveCatalogItemInput struct {
	ID                *string
	Code              *string
	Name              string
	Category          string
	Unit              string
	UnitCost          int64
	SuggestedSupplier *string
	Notes             *string
}

type ListQuery struct {
	Category string
	Search   string
}

type Repository interface {
	List(ctx context.Context, tenantID string, query ListQuery) ([]CatalogItemResponse, error)
	Create(ctx context.Context, tenantID, userID string, input SaveCatalogItemInput) (*CatalogItemResponse, error)
	Update(ctx context.Context, id, tenantID string, input SaveCatalogItemInput) (*CatalogItemResponse, error)
	Delete(ctx context.Context, id, tenantID string) (bool, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

const selectCols = `id, code, name, category, unit, unit_cost, suggested_supplier, notes, created_at, updated_at`

func scanItem(row pgx.Row) (CatalogItemResponse, error) {
	var item CatalogItemResponse
	err := row.Scan(
		&item.ID, &item.Code, &item.Name, &item.Category, &item.Unit,
		&item.UnitCost, &item.SuggestedSupplier, &item.Notes, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return CatalogItemResponse{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func (r *PGRepository) List(ctx context.Context, tenantID string, query ListQuery) ([]CatalogItemResponse, error) {
	where := []string{"tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2
	if query.Category != "" {
		where = append(where, fmt.Sprintf("category = $%d", argIdx))
		args = append(args, query.Category)
		argIdx++
	}
	if query.Search != "" {
		where = append(where, fmt.Sprintf("(name ILIKE $%d OR COALESCE(code, '') ILIKE $%d OR COALESCE(suggested_supplier, '') ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, "%"+httpx.EscapeLike(query.Search)+"%")
	}

	rows, err := r.pool.Query(ctx, `SELECT `+selectCols+` FROM catalog_items WHERE `+strings.Join(where, " AND ")+` ORDER BY created_at ASC, name ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]CatalogItemResponse, 0)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *PGRepository) Create(ctx context.Context, tenantID, userID string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	id := uuid.NewString()
	if input.ID != nil {
		id = *input.ID
	}
	now := time.Now().UTC()
	item, err := scanItem(r.pool.QueryRow(ctx, `
		INSERT INTO catalog_items (id, tenant_id, code, name, category, unit, unit_cost, suggested_supplier, notes, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
		RETURNING `+selectCols,
		id, tenantID, input.Code, input.Name, input.Category, input.Unit, input.UnitCost, input.SuggestedSupplier, input.Notes, userID, now,
	))
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *PGRepository) Update(ctx context.Context, id, tenantID string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	item, err := scanItem(r.pool.QueryRow(ctx, `
		UPDATE catalog_items
		SET code = $1,
		    name = $2,
		    category = $3,
		    unit = $4,
		    unit_cost = $5,
		    suggested_supplier = $6,
		    notes = $7,
		    updated_at = $8
		WHERE id = $9 AND tenant_id = $10
		RETURNING `+selectCols,
		input.Code, input.Name, input.Category, input.Unit, input.UnitCost, input.SuggestedSupplier, input.Notes, time.Now().UTC(), id, tenantID,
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
	tag, err := r.pool.Exec(ctx, `DELETE FROM catalog_items WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func ptrStr(s string) *string {
	return &s
}

var defaultSeedItems = []SaveCatalogItemInput{
	{Code: ptrStr("M-01"), Name: "Cemento Gris Argos Tipo UG (bulto 50kg)", Category: "material", Unit: "un", UnitCost: 3450000, SuggestedSupplier: ptrStr("Construrama / Homecenter"), Notes: ptrStr("Cemento estructural para mampostería, pañete y morteros de pega")},
	{Code: ptrStr("M-02"), Name: "Arena de revoque lavada", Category: "material", Unit: "m³", UnitCost: 8500000, SuggestedSupplier: ptrStr("Cantera Río Claro"), Notes: ptrStr("Arena fina de peña lavada libre de materia orgánica")},
	{Code: ptrStr("M-03"), Name: "Ladrillo tolete común 6x12x24cm", Category: "material", Unit: "un", UnitCost: 145000, SuggestedSupplier: ptrStr("Ladrillera Santafé"), Notes: ptrStr("Para mampostería no estructural y divisiones")},
	{Code: ptrStr("M-04"), Name: "Placa Drywall Yeso Gyplac 1/2 pulgada (1.22x2.44m)", Category: "material", Unit: "un", UnitCost: 4890000, SuggestedSupplier: ptrStr("Drywall SAS"), Notes: ptrStr("Placa estándar para cielo rasos y muros")},
	{Code: ptrStr("M-05"), Name: "Pintura Vinilo Tipo 1 Blanco Superlavable (cuñete 5 gal)", Category: "material", Unit: "gl", UnitCost: 6800000, SuggestedSupplier: ptrStr("Pintuco / Corona"), Notes: ptrStr("Máximo cubrimiento en muros interiores")},
	{Code: ptrStr("M-06"), Name: "Cerámica Corona 30x60cm piso/pared", Category: "material", Unit: "m²", UnitCost: 4650000, SuggestedSupplier: ptrStr("Almacenes Corona"), Notes: ptrStr("Enchape para pisos y muros de baño y cocina")},
	{Code: ptrStr("MO-01"), Name: "Oficial de Obra / Enchapador (Jornal 8h)", Category: "labor", Unit: "dia", UnitCost: 9500000, SuggestedSupplier: ptrStr("Cuadrilla Directa"), Notes: ptrStr("Incluye dotación básica y herramientas de mano")},
	{Code: ptrStr("MO-02"), Name: "Ayudante Práctico de Construcción (Jornal 8h)", Category: "labor", Unit: "dia", UnitCost: 6500000, SuggestedSupplier: ptrStr("Cuadrilla Directa"), Notes: ptrStr("Acarreo de materiales, cargue de escombros y limpieza")},
	{Code: ptrStr("EQ-01"), Name: "Alquiler Trompo Mezclador 1 bulto con operador", Category: "equipment", Unit: "dia", UnitCost: 12000000, SuggestedSupplier: ptrStr("Equipos & Andamios"), Notes: ptrStr("Combustible y transporte incluidos")},
	{Code: ptrStr("SC-01"), Name: "Instalación de Red Hidrosanitaria Completa", Category: "subcontract", Unit: "glb", UnitCost: 85000000, SuggestedSupplier: ptrStr("Plomería Técnica Especializada"), Notes: ptrStr("Tubería PVC presión y sanitaria con pruebas hidrostáticas")},
}

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context, tenantID string, query ListQuery) ([]CatalogItemResponse, error) {
	return s.repo.List(ctx, tenantID, query)
}

func (s *Service) Create(ctx context.Context, tenantID, userID string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	res, err := s.repo.Create(ctx, tenantID, userID, input)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "CONFLICT", "Ya existe un insumo con ese ID")
		}
		return nil, err
	}
	return res, nil
}

func (s *Service) SeedDefaults(ctx context.Context, tenantID, userID string) ([]CatalogItemResponse, error) {
	existing, err := s.repo.List(ctx, tenantID, ListQuery{})
	if err != nil {
		return nil, err
	}
	existingByCode := make(map[string]struct{}, len(existing))
	for _, it := range existing {
		if it.Code != nil && *it.Code != "" {
			existingByCode[*it.Code] = struct{}{}
		}
	}
	for _, seed := range defaultSeedItems {
		if seed.Code != nil {
			if _, ok := existingByCode[*seed.Code]; ok {
				continue
			}
		}
		if _, err := s.repo.Create(ctx, tenantID, userID, seed); err != nil {
			return nil, err
		}
	}
	return s.repo.List(ctx, tenantID, ListQuery{})
}

func (s *Service) Update(ctx context.Context, tenantID, id string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	res, err := s.repo.Update(ctx, id, tenantID, input)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El insumo no existe")
	}
	return res, nil
}

func (s *Service) Delete(ctx context.Context, tenantID, id string) error {
	deleted, err := s.repo.Delete(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El insumo no existe")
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
	r.With(sec.RequirePermissions("crm.quotes.view")).Get("/catalog", h.list)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Post("/catalog", h.create)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Post("/catalog/seed", h.seed)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Put("/catalog/{id}", h.update)
	r.With(sec.RequirePermissions("crm.quotes.manage")).Delete("/catalog/{id}", h.delete)
}

type catalogItemPayload struct {
	ID                *string `json:"id"`
	Code              *string `json:"code"`
	Name              string  `json:"name"`
	Category          string  `json:"category"`
	Unit              string  `json:"unit"`
	UnitCost          int64   `json:"unitCost"`
	SuggestedSupplier *string `json:"suggestedSupplier"`
	Notes             *string `json:"notes"`
}

func optionalTrimmed(ptr *string, maxRunes int, path string, issues *[]httpx.ValidationIssue) *string {
	if ptr == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*ptr)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		*issues = append(*issues, httpx.ValidationIssue{
			Path:    path,
			Message: fmt.Sprintf("No puede superar %d caracteres", maxRunes),
		})
		return nil
	}
	return &trimmed
}

func parseSaveCatalogPayload(r *http.Request, allowID bool) (SaveCatalogItemInput, error) {
	var body catalogItemPayload
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		return SaveCatalogItemInput{}, err
	}

	var issues []httpx.ValidationIssue
	var idPtr *string
	if allowID && body.ID != nil && strings.TrimSpace(*body.ID) != "" {
		parsed, err := httpx.ParseUUID(*body.ID, "El ID del insumo debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "id", Message: "El ID del insumo debe ser un UUID válido"})
		} else {
			idPtr = &parsed
		}
	}

	name := strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 180 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener entre 2 y 180 caracteres"})
	}

	category := strings.TrimSpace(body.Category)
	if _, ok := validCategories[category]; !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "category", Message: "Categoría inválida; use material, labor, subcontract o equipment"})
	}

	unit := strings.TrimSpace(body.Unit)
	if n := utf8.RuneCountInString(unit); n < 1 || n > 30 {
		issues = append(issues, httpx.ValidationIssue{Path: "unit", Message: "La unidad debe tener entre 1 y 30 caracteres"})
	}

	if body.UnitCost < 0 {
		issues = append(issues, httpx.ValidationIssue{Path: "unitCost", Message: "El costo unitario no puede ser negativo"})
	}

	code := optionalTrimmed(body.Code, 40, "code", &issues)
	supplier := optionalTrimmed(body.SuggestedSupplier, 150, "suggestedSupplier", &issues)
	notes := optionalTrimmed(body.Notes, 500, "notes", &issues)

	if len(issues) > 0 {
		return SaveCatalogItemInput{}, httpx.ValidationError("Datos inválidos", issues...)
	}

	return SaveCatalogItemInput{
		ID:                idPtr,
		Code:              code,
		Name:              name,
		Category:          category,
		Unit:              unit,
		UnitCost:          body.UnitCost,
		SuggestedSupplier: supplier,
		Notes:             notes,
	}, nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue
	category := strings.TrimSpace(q.Get("category"))
	if category != "" {
		if _, ok := validCategories[category]; !ok {
			issues = append(issues, httpx.ValidationIssue{Path: "category", Message: "Categoría inválida"})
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

	items, err := h.service.List(r.Context(), authCtx.TenantID, ListQuery{Category: category, Search: search})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	input, err := parseSaveCatalogPayload(r, true)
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

func (h *Handler) seed(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	items, err := h.service.SeedDefaults(r.Context(), authCtx.TenantID, authCtx.UserID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"data": items})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del insumo debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	input, err := parseSaveCatalogPayload(r, false)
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
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del insumo debe ser un UUID válido")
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
