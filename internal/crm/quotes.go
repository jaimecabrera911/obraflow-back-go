package crm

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

var QuoteUnits = map[string]struct{}{
	"m2": {}, "m3": {}, "kg": {}, "ml": {}, "pza": {},
	"glb": {}, "ton": {}, "dia": {}, "mes": {},
}

var allowedQuoteTransitions = map[string][]string{
	"draft":    {"sent"},
	"sent":     {"approved", "rejected"},
	"approved": {},
	"rejected": {},
}

type QuoteItemResponse struct {
	ID          string `json:"id"`
	Position    int    `json:"position"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Unit        string `json:"unit"`
	Quantity    int64  `json:"quantity"`
	UnitPrice   int64  `json:"unitPrice"`
	TotalPrice  int64  `json:"totalPrice"`
}

type QuoteResponse struct {
	ID         string              `json:"id"`
	DealID     string              `json:"dealId"`
	Code       string              `json:"code"`
	Status     string              `json:"status"`
	Currency   string              `json:"currency"`
	TaxRate    int                 `json:"taxRate"`
	Subtotal   int64               `json:"subtotal"`
	TaxAmount  int64               `json:"taxAmount"`
	Total      int64               `json:"total"`
	ValidUntil *time.Time          `json:"validUntil"`
	Notes      *string             `json:"notes"`
	Items      []QuoteItemResponse `json:"items"`
	CreatedAt  time.Time           `json:"createdAt"`
	UpdatedAt  time.Time           `json:"updatedAt"`
}

type QuoteItemInput struct {
	Category    string
	Description string
	Unit        string
	Quantity    int64
	UnitPrice   int64
}

type PricedQuoteItem struct {
	Position    int
	Category    string
	Description string
	Unit        string
	Quantity    int64
	UnitPrice   int64
	TotalPrice  int64
}

type QuoteHeader struct {
	Code       string
	Currency   string
	TaxRate    int
	Subtotal   int64
	TaxAmount  int64
	Total      int64
	ValidUntil *time.Time
	Notes      *string
}

type CreateQuoteInput struct {
	Code       string
	Currency   *string
	TaxRate    *int
	ValidUntil *time.Time
	Notes      *string
	Items      []QuoteItemInput
}

type UpdateQuoteInput struct {
	Code       *string
	Currency   *string
	TaxRate    *int
	ValidUntil httpx.Optional[time.Time]
	Notes      httpx.Optional[string]
	Items      []QuoteItemInput
}

type QuotesRepository interface {
	DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error)
	ListQuotesByDeal(ctx context.Context, dealID, tenantID string) ([]QuoteResponse, error)
	FindQuoteByID(ctx context.Context, id, tenantID string) (*QuoteResponse, error)
	CreateQuote(ctx context.Context, tenantID, dealID string, header QuoteHeader, items []PricedQuoteItem) (string, error)
	UpdateDraftQuote(ctx context.Context, id, tenantID string, header QuoteHeader, items []PricedQuoteItem) (bool, error)
	ChangeStatus(ctx context.Context, id, tenantID, from, to string) (bool, error)
}

type PGQuotesRepository struct {
	pool *pgxpool.Pool
}

func NewPGQuotesRepository(pool *pgxpool.Pool) *PGQuotesRepository {
	return &PGQuotesRepository{pool: pool}
}

func (r *PGQuotesRepository) DealExistsForTenant(ctx context.Context, dealID, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM crm_deals WHERE id = $1 AND tenant_id = $2)`, dealID, tenantID).Scan(&exists)
	return exists, err
}

func scanQuoteHeader(row pgx.Row) (QuoteResponse, error) {
	var q QuoteResponse
	err := row.Scan(
		&q.ID, &q.DealID, &q.Code, &q.Status, &q.Currency, &q.TaxRate,
		&q.Subtotal, &q.TaxAmount, &q.Total, &q.ValidUntil, &q.Notes,
		&q.CreatedAt, &q.UpdatedAt,
	)
	if err != nil {
		return QuoteResponse{}, err
	}
	q.ValidUntil = httpx.UTCPtr(q.ValidUntil)
	q.CreatedAt = q.CreatedAt.UTC()
	q.UpdatedAt = q.UpdatedAt.UTC()
	q.Items = make([]QuoteItemResponse, 0)
	return q, nil
}

const quoteColumns = `id, deal_id, code, status, currency, tax_rate, subtotal, tax_amount, total, valid_until, notes, created_at, updated_at`

func (r *PGQuotesRepository) attachItems(ctx context.Context, quotes []QuoteResponse) ([]QuoteResponse, error) {
	if len(quotes) == 0 {
		return quotes, nil
	}
	ids := make([]string, len(quotes))
	indexByID := make(map[string]int, len(quotes))
	for i := range quotes {
		ids[i] = quotes[i].ID
		indexByID[quotes[i].ID] = i
	}

	rows, err := r.pool.Query(ctx, `
		SELECT id, quote_id, position, category, description, unit, quantity, unit_price, total_price
		FROM crm_quote_items
		WHERE quote_id = ANY($1::uuid[])
		ORDER BY position ASC
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var quoteID string
		var item QuoteItemResponse
		if err := rows.Scan(&item.ID, &quoteID, &item.Position, &item.Category, &item.Description, &item.Unit, &item.Quantity, &item.UnitPrice, &item.TotalPrice); err != nil {
			return nil, err
		}
		if idx, ok := indexByID[quoteID]; ok {
			quotes[idx].Items = append(quotes[idx].Items, item)
		}
	}
	return quotes, rows.Err()
}

func (r *PGQuotesRepository) ListQuotesByDeal(ctx context.Context, dealID, tenantID string) ([]QuoteResponse, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+quoteColumns+` FROM crm_quotes
		WHERE deal_id = $1 AND tenant_id = $2
		ORDER BY created_at ASC
	`, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	quotes := make([]QuoteResponse, 0)
	for rows.Next() {
		q, err := scanQuoteHeader(rows)
		if err != nil {
			return nil, err
		}
		quotes = append(quotes, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return r.attachItems(ctx, quotes)
}

func (r *PGQuotesRepository) FindQuoteByID(ctx context.Context, id, tenantID string) (*QuoteResponse, error) {
	q, err := scanQuoteHeader(r.pool.QueryRow(ctx, `
		SELECT `+quoteColumns+` FROM crm_quotes WHERE id = $1 AND tenant_id = $2
	`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	withItems, err := r.attachItems(ctx, []QuoteResponse{q})
	if err != nil {
		return nil, err
	}
	return &withItems[0], nil
}

func (r *PGQuotesRepository) CreateQuote(ctx context.Context, tenantID, dealID string, header QuoteHeader, items []PricedQuoteItem) (string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var quoteID string
	err = tx.QueryRow(ctx, `
		INSERT INTO crm_quotes (tenant_id, deal_id, code, currency, tax_rate, subtotal, tax_amount, total, valid_until, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, tenantID, dealID, header.Code, header.Currency, header.TaxRate, header.Subtotal, header.TaxAmount, header.Total, header.ValidUntil, header.Notes).Scan(&quoteID)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return "", httpx.NewError(http.StatusConflict, "QUOTE_CODE_ALREADY_EXISTS", "Ya existe una cotización con ese código")
		}
		return "", err
	}

	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_quote_items (quote_id, position, category, description, unit, quantity, unit_price, total_price)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, quoteID, item.Position, item.Category, item.Description, item.Unit, item.Quantity, item.UnitPrice, item.TotalPrice); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return quoteID, nil
}

func (r *PGQuotesRepository) UpdateDraftQuote(ctx context.Context, id, tenantID string, header QuoteHeader, items []PricedQuoteItem) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var updatedID string
	err = tx.QueryRow(ctx, `
		UPDATE crm_quotes
		SET code = $1, currency = $2, tax_rate = $3, subtotal = $4, tax_amount = $5, total = $6,
		    valid_until = $7, notes = $8, updated_at = $9
		WHERE id = $10 AND tenant_id = $11 AND status = 'draft'
		RETURNING id
	`, header.Code, header.Currency, header.TaxRate, header.Subtotal, header.TaxAmount, header.Total,
		header.ValidUntil, header.Notes, time.Now().UTC(), id, tenantID).Scan(&updatedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return false, httpx.NewError(http.StatusConflict, "QUOTE_CODE_ALREADY_EXISTS", "Ya existe una cotización con ese código")
		}
		return false, err
	}

	if _, err := tx.Exec(ctx, `DELETE FROM crm_quote_items WHERE quote_id = $1`, id); err != nil {
		return false, err
	}
	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_quote_items (quote_id, position, category, description, unit, quantity, unit_price, total_price)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, id, item.Position, item.Category, item.Description, item.Unit, item.Quantity, item.UnitPrice, item.TotalPrice); err != nil {
			return false, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *PGQuotesRepository) ChangeStatus(ctx context.Context, id, tenantID, from, to string) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	var dealID string
	var total int64
	err = tx.QueryRow(ctx, `
		UPDATE crm_quotes SET status = $1, updated_at = $2
		WHERE id = $3 AND tenant_id = $4 AND status = $5
		RETURNING deal_id, total
	`, to, now, id, tenantID, from).Scan(&dealID, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if to == "approved" {
		if _, err := tx.Exec(ctx, `
			UPDATE crm_deals SET estimated_value = $1, updated_at = $2
			WHERE id = $3 AND tenant_id = $4
		`, total, now, dealID, tenantID); err != nil {
			return false, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// PriceItems computes line totals in centavos (quantity is base x100).
func PriceItems(items []QuoteItemInput) []PricedQuoteItem {
	priced := make([]PricedQuoteItem, len(items))
	for i, item := range items {
		totalPrice := (item.Quantity*item.UnitPrice + 50) / 100
		priced[i] = PricedQuoteItem{
			Position:    i + 1,
			Category:    item.Category,
			Description: item.Description,
			Unit:        item.Unit,
			Quantity:    item.Quantity,
			UnitPrice:   item.UnitPrice,
			TotalPrice:  totalPrice,
		}
	}
	return priced
}

// BuildQuoteHeader computes subtotal, taxAmount, and total from priced items.
func BuildQuoteHeader(code, currency string, taxRate int, validUntil *time.Time, notes *string, items []PricedQuoteItem) QuoteHeader {
	var subtotal int64
	for _, item := range items {
		subtotal += item.TotalPrice
	}
	taxAmount := (subtotal*int64(taxRate) + 5000) / 10000
	return QuoteHeader{
		Code:       code,
		Currency:   currency,
		TaxRate:    taxRate,
		Subtotal:   subtotal,
		TaxAmount:  taxAmount,
		Total:      subtotal + taxAmount,
		ValidUntil: validUntil,
		Notes:      notes,
	}
}

type QuotesService struct {
	repo            QuotesRepository
	defaultCurrency string
}

func NewQuotesService(repo QuotesRepository, defaultCurrency string) *QuotesService {
	if defaultCurrency == "" {
		defaultCurrency = DefaultCurrency
	}
	return &QuotesService{repo: repo, defaultCurrency: defaultCurrency}
}

func (s *QuotesService) ListQuotes(ctx context.Context, tenantID, dealID string) ([]QuoteResponse, error) {
	ok, err := s.repo.DealExistsForTenant(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}
	return s.repo.ListQuotesByDeal(ctx, dealID, tenantID)
}

func (s *QuotesService) GetQuote(ctx context.Context, tenantID, id string) (*QuoteResponse, error) {
	q, err := s.repo.FindQuoteByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "La cotización no existe")
	}
	return q, nil
}

func (s *QuotesService) CreateQuote(ctx context.Context, tenantID, dealID string, input CreateQuoteInput) (*QuoteResponse, error) {
	ok, err := s.repo.DealExistsForTenant(ctx, dealID, tenantID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El trato no existe")
	}

	currency := s.defaultCurrency
	if input.Currency != nil {
		currency = *input.Currency
	}
	taxRate := 0
	if input.TaxRate != nil {
		taxRate = *input.TaxRate
	}
	items := PriceItems(input.Items)
	header := BuildQuoteHeader(input.Code, currency, taxRate, input.ValidUntil, input.Notes, items)

	id, err := s.repo.CreateQuote(ctx, tenantID, dealID, header, items)
	if err != nil {
		return nil, err
	}
	return s.GetQuote(ctx, tenantID, id)
}

func (s *QuotesService) UpdateQuote(ctx context.Context, tenantID, id string, input UpdateQuoteInput) (*QuoteResponse, error) {
	current, err := s.GetQuote(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if current.Status != "draft" {
		return nil, httpx.NewError(http.StatusConflict, "QUOTE_NOT_EDITABLE", "La cotización no es editable en su estado actual")
	}

	rawItems := input.Items
	if rawItems == nil {
		rawItems = make([]QuoteItemInput, len(current.Items))
		for i, item := range current.Items {
			rawItems[i] = QuoteItemInput{
				Category:    item.Category,
				Description: item.Description,
				Unit:        item.Unit,
				Quantity:    item.Quantity,
				UnitPrice:   item.UnitPrice,
			}
		}
	}
	items := PriceItems(rawItems)

	code := current.Code
	if input.Code != nil {
		code = *input.Code
	}
	currency := current.Currency
	if input.Currency != nil {
		currency = *input.Currency
	}
	taxRate := current.TaxRate
	if input.TaxRate != nil {
		taxRate = *input.TaxRate
	}
	validUntil := current.ValidUntil
	if input.ValidUntil.Set {
		validUntil = input.ValidUntil.Value
	}
	notes := current.Notes
	if input.Notes.Set {
		notes = input.Notes.Value
	}

	header := BuildQuoteHeader(code, currency, taxRate, validUntil, notes, items)
	updated, err := s.repo.UpdateDraftQuote(ctx, id, tenantID, header, items)
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, httpx.NewError(http.StatusConflict, "QUOTE_NOT_EDITABLE", "La cotización no es editable en su estado actual")
	}
	return s.GetQuote(ctx, tenantID, id)
}

func (s *QuotesService) ChangeStatus(ctx context.Context, tenantID, id, to string) (*QuoteResponse, error) {
	current, err := s.GetQuote(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	from := current.Status
	allowed := false
	for _, next := range allowedQuoteTransitions[from] {
		if next == to {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, httpx.NewError(http.StatusConflict, "QUOTE_INVALID_STATUS_TRANSITION", "No se puede pasar una cotización de "+from+" a "+to)
	}

	changed, err := s.repo.ChangeStatus(ctx, id, tenantID, from, to)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, httpx.NewError(http.StatusConflict, "QUOTE_INVALID_STATUS_TRANSITION", "No se puede pasar una cotización de "+from+" a "+to)
	}
	return s.GetQuote(ctx, tenantID, id)
}

type QuotesHandler struct {
	service *QuotesService
}

func NewQuotesHandler(service *QuotesService) *QuotesHandler {
	return &QuotesHandler{service: service}
}

func (h *QuotesHandler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.Route("/crm", func(r chi.Router) {
		r.With(sec.RequirePermissions("crm.quotes.view")).Get("/deals/{dealId}/quotes", h.listQuotes)
		r.With(sec.RequirePermissions("crm.quotes.manage")).Post("/deals/{dealId}/quotes", h.createQuote)
		r.With(sec.RequirePermissions("crm.quotes.view")).Get("/quotes/{id}", h.getQuote)
		r.With(sec.RequirePermissions("crm.quotes.manage")).Patch("/quotes/{id}", h.updateQuote)
		r.With(sec.RequirePermissions("crm.quotes.manage")).Post("/quotes/{id}/status", h.changeStatus)
	})
}

type rawQuoteItem struct {
	Category    string `json:"category"`
	Description string `json:"description"`
	Unit        string `json:"unit"`
	Quantity    *int64 `json:"quantity"`
	UnitPrice   *int64 `json:"unitPrice"`
}

func parseQuoteItems(rawItems []rawQuoteItem, issues *[]httpx.ValidationIssue) []QuoteItemInput {
	items := make([]QuoteItemInput, 0, len(rawItems))
	for i, raw := range rawItems {
		cat := strings.TrimSpace(raw.Category)
		if n := utf8.RuneCountInString(cat); n < 1 || n > 120 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "items", Message: "La categoría debe tener entre 1 y 120 caracteres"})
		}
		desc := strings.TrimSpace(raw.Description)
		if n := utf8.RuneCountInString(desc); n < 2 || n > 255 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "items", Message: "La descripción debe tener entre 2 y 255 caracteres"})
		}
		if _, ok := QuoteUnits[raw.Unit]; !ok {
			*issues = append(*issues, httpx.ValidationIssue{Path: "items", Message: "La unidad de medida no es válida"})
		}
		var qty int64
		if raw.Quantity == nil || *raw.Quantity <= 0 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "items", Message: "La cantidad debe ser mayor a 0"})
		} else {
			qty = *raw.Quantity
		}
		var unitPrice int64
		if raw.UnitPrice == nil || *raw.UnitPrice < 0 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "items", Message: "El precio unitario no puede ser negativo"})
		} else {
			unitPrice = *raw.UnitPrice
		}
		_ = i
		items = append(items, QuoteItemInput{
			Category:    cat,
			Description: desc,
			Unit:        raw.Unit,
			Quantity:    qty,
			UnitPrice:   unitPrice,
		})
	}
	return items
}

func (h *QuotesHandler) listQuotes(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	list, err := h.service.ListQuotes(r.Context(), authCtx.TenantID, dealID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
}

func (h *QuotesHandler) createQuote(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	dealID, err := httpx.ParseUUID(chi.URLParam(r, "dealId"), "El ID del trato debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Code       string                 `json:"code"`
		Currency   *string                `json:"currency"`
		TaxRate    *int                   `json:"taxRate"`
		ValidUntil httpx.Optional[string] `json:"validUntil"`
		Notes      httpx.Optional[string] `json:"notes"`
		Items      []rawQuoteItem         `json:"items"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	code := strings.TrimSpace(body.Code)
	if n := utf8.RuneCountInString(code); n < 1 || n > 30 {
		issues = append(issues, httpx.ValidationIssue{Path: "code", Message: "El código debe tener entre 1 y 30 caracteres"})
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
	if body.TaxRate != nil && (*body.TaxRate < 0 || *body.TaxRate > 10000) {
		issues = append(issues, httpx.ValidationIssue{Path: "taxRate", Message: "El impuesto debe estar entre 0 y 10000"})
	}
	validUntil := parseOptISO8601("validUntil", body.ValidUntil, "La validez debe ser ISO 8601 UTC", &issues)
	notes := validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)

	if len(body.Items) < 1 {
		issues = append(issues, httpx.ValidationIssue{Path: "items", Message: "La cotización debe tener al menos una partida"})
	} else if len(body.Items) > 500 {
		issues = append(issues, httpx.ValidationIssue{Path: "items", Message: "La cotización no puede superar 500 partidas"})
	}
	items := parseQuoteItems(body.Items, &issues)

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateQuote(r.Context(), authCtx.TenantID, dealID, CreateQuoteInput{
		Code:       code,
		Currency:   currency,
		TaxRate:    body.TaxRate,
		ValidUntil: validUntil.Value,
		Notes:      notes.Value,
		Items:      items,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *QuotesHandler) getQuote(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la cotización debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetQuote(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *QuotesHandler) updateQuote(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la cotización debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Code       *string                `json:"code"`
		Currency   *string                `json:"currency"`
		TaxRate    *int                   `json:"taxRate"`
		ValidUntil httpx.Optional[string] `json:"validUntil"`
		Notes      httpx.Optional[string] `json:"notes"`
		Items      []rawQuoteItem         `json:"items"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.Code == nil && body.Currency == nil && body.TaxRate == nil &&
		!body.ValidUntil.Set && !body.Notes.Set && body.Items == nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "", Message: "Debe enviar al menos un campo para actualizar"}))
		return
	}

	var issues []httpx.ValidationIssue
	var input UpdateQuoteInput
	if body.Code != nil {
		v := strings.TrimSpace(*body.Code)
		if n := utf8.RuneCountInString(v); n < 1 || n > 30 {
			issues = append(issues, httpx.ValidationIssue{Path: "code", Message: "El código debe tener entre 1 y 30 caracteres"})
		} else {
			input.Code = &v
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
	if body.TaxRate != nil {
		if *body.TaxRate < 0 || *body.TaxRate > 10000 {
			issues = append(issues, httpx.ValidationIssue{Path: "taxRate", Message: "El impuesto debe estar entre 0 y 10000"})
		} else {
			input.TaxRate = body.TaxRate
		}
	}
	input.ValidUntil = parseOptISO8601("validUntil", body.ValidUntil, "La validez debe ser ISO 8601 UTC", &issues)
	input.Notes = validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)
	if body.Items != nil {
		if len(body.Items) < 1 {
			issues = append(issues, httpx.ValidationIssue{Path: "items", Message: "La cotización debe tener al menos una partida"})
		} else if len(body.Items) > 500 {
			issues = append(issues, httpx.ValidationIssue{Path: "items", Message: "La cotización no puede superar 500 partidas"})
		}
		input.Items = parseQuoteItems(body.Items, &issues)
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UpdateQuote(r.Context(), authCtx.TenantID, id, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *QuotesHandler) changeStatus(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la cotización debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.Status != "sent" && body.Status != "approved" && body.Status != "rejected" {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "status", Message: "El estado debe ser 'sent', 'approved' o 'rejected'"}))
		return
	}

	res, err := h.service.ChangeStatus(r.Context(), authCtx.TenantID, id, body.Status)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
