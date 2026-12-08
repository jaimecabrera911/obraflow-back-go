package crm

import (
	"context"
	"errors"
	"fmt"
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

type BranchSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

type CrmContact struct {
	ID        string    `json:"id"`
	ClientID  string    `json:"clientId"`
	Name      string    `json:"name"`
	JobTitle  *string   `json:"jobTitle"`
	Email     *string   `json:"email"`
	Phone     *string   `json:"phone"`
	IsPrimary bool      `json:"isPrimary"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ClientResponse struct {
	ID         string        `json:"id"`
	BranchID   string        `json:"branchId"`
	Branch     BranchSummary `json:"branch"`
	Name       string        `json:"name"`
	TaxID      *string       `json:"taxId"`
	Email      *string       `json:"email"`
	Phone      *string       `json:"phone"`
	Address    *string       `json:"address"`
	City       *string       `json:"city"`
	Notes      *string       `json:"notes"`
	Status     string        `json:"status"`
	DealsCount int           `json:"dealsCount"`
	CreatedAt  time.Time     `json:"createdAt"`
	UpdatedAt  time.Time     `json:"updatedAt"`
}

type ClientDetailResponse struct {
	ClientResponse
	Contacts []CrmContact `json:"contacts"`
}

type ClientListItemResponse struct {
	ClientResponse
	PrimaryContact *CrmContact `json:"primaryContact"`
}

type ListClientsQuery struct {
	BranchID string
	Search   string
	Status   string
	Page     int
	Limit    int
}

type ListClientsResponse struct {
	Data []ClientListItemResponse `json:"data"`
	Meta httpx.PaginationMeta     `json:"meta"`
}

type ContactInput struct {
	Name      string
	JobTitle  *string
	Email     *string
	Phone     *string
	IsPrimary bool
}

type CreateClientInput struct {
	BranchID *string
	Name     string
	TaxID    *string
	Email    *string
	Phone    *string
	Address  *string
	City     *string
	Notes    *string
	Contacts []ContactInput
}

type UpdateClientInput struct {
	BranchID *string
	Name     *string
	TaxID    httpx.Optional[string]
	Email    httpx.Optional[string]
	Phone    httpx.Optional[string]
	Address  httpx.Optional[string]
	City     httpx.Optional[string]
	Notes    httpx.Optional[string]
}

type BranchStatus struct {
	ID     string
	Status string
}

type ClientsRepository interface {
	FindBranchForTenant(ctx context.Context, branchID, tenantID string) (*BranchStatus, error)
	FindDefaultBranch(ctx context.Context, tenantID string) (*BranchStatus, error)
	ListClients(ctx context.Context, tenantID string, query ListClientsQuery) ([]ClientResponse, httpx.PaginationMeta, error)
	FindClientByID(ctx context.Context, id, tenantID string) (*ClientResponse, error)
	FindPrimaryContacts(ctx context.Context, clientIDs []string) ([]CrmContact, error)
	FindContactsByClientID(ctx context.Context, clientID string) ([]CrmContact, error)
	CreateClient(ctx context.Context, tenantID, branchID string, input CreateClientInput) (string, error)
	UpdateClient(ctx context.Context, id, tenantID string, input UpdateClientInput) error
	AddContact(ctx context.Context, clientID string, input ContactInput) (*CrmContact, error)
	DeleteContact(ctx context.Context, clientID, contactID string) (bool, error)
}

type PGClientsRepository struct {
	pool *pgxpool.Pool
}

func NewPGClientsRepository(pool *pgxpool.Pool) *PGClientsRepository {
	return &PGClientsRepository{pool: pool}
}

func (r *PGClientsRepository) FindBranchForTenant(ctx context.Context, branchID, tenantID string) (*BranchStatus, error) {
	var b BranchStatus
	err := r.pool.QueryRow(ctx, `SELECT id, status FROM branches WHERE id = $1 AND tenant_id = $2`, branchID, tenantID).
		Scan(&b.ID, &b.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &b, err
}

func (r *PGClientsRepository) FindDefaultBranch(ctx context.Context, tenantID string) (*BranchStatus, error) {
	var b BranchStatus
	err := r.pool.QueryRow(ctx, `SELECT id, status FROM branches WHERE tenant_id = $1 AND is_default = true`, tenantID).
		Scan(&b.ID, &b.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &b, err
}

func scanClientRow(row pgx.Row) (ClientResponse, error) {
	var c ClientResponse
	err := row.Scan(
		&c.ID, &c.BranchID, &c.Name, &c.TaxID, &c.Email, &c.Phone, &c.Address, &c.City, &c.Notes, &c.Status,
		&c.CreatedAt, &c.UpdatedAt, &c.Branch.ID, &c.Branch.Name, &c.Branch.Code, &c.DealsCount,
	)
	if err != nil {
		return ClientResponse{}, err
	}
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	return c, nil
}

const clientSelectSQL = `
	SELECT c.id, c.branch_id, c.name, c.tax_id, c.email, c.phone, c.address, c.city, c.notes, c.status,
	       c.created_at, c.updated_at, b.id, b.name, b.code,
	       (SELECT count(*)::int FROM crm_deals d WHERE d.client_id = c.id) AS deals_count
	FROM crm_clients c
	INNER JOIN branches b ON b.id = c.branch_id
`

func (r *PGClientsRepository) ListClients(ctx context.Context, tenantID string, query ListClientsQuery) ([]ClientResponse, httpx.PaginationMeta, error) {
	where := []string{"c.tenant_id = $1"}
	args := []any{tenantID}
	argIdx := 2

	if query.BranchID != "" {
		where = append(where, fmt.Sprintf("c.branch_id = $%d", argIdx))
		args = append(args, query.BranchID)
		argIdx++
	}
	if query.Status != "" {
		where = append(where, fmt.Sprintf("c.status = $%d", argIdx))
		args = append(args, query.Status)
		argIdx++
	}
	if query.Search != "" {
		where = append(where, fmt.Sprintf("(c.name ILIKE $%d OR c.tax_id ILIKE $%d OR c.email ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, "%"+httpx.EscapeLike(query.Search)+"%")
		argIdx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*)::int FROM crm_clients c WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, httpx.PaginationMeta{}, err
	}

	queryArgs := append(append([]any(nil), args...), query.Limit, (query.Page-1)*query.Limit)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		%s WHERE %s
		ORDER BY c.name ASC, c.created_at DESC
		LIMIT $%d OFFSET $%d
	`, clientSelectSQL, whereSQL, argIdx, argIdx+1), queryArgs...)
	if err != nil {
		return nil, httpx.PaginationMeta{}, err
	}
	defer rows.Close()

	list := make([]ClientResponse, 0)
	for rows.Next() {
		c, err := scanClientRow(rows)
		if err != nil {
			return nil, httpx.PaginationMeta{}, err
		}
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, httpx.PaginationMeta{}, err
	}
	return list, httpx.NewPaginationMeta(query.Page, query.Limit, total), nil
}

func (r *PGClientsRepository) FindClientByID(ctx context.Context, id, tenantID string) (*ClientResponse, error) {
	c, err := scanClientRow(r.pool.QueryRow(ctx, clientSelectSQL+` WHERE c.id = $1 AND c.tenant_id = $2`, id, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func scanContacts(rows pgx.Rows) ([]CrmContact, error) {
	list := make([]CrmContact, 0)
	for rows.Next() {
		var ct CrmContact
		if err := rows.Scan(&ct.ID, &ct.ClientID, &ct.Name, &ct.JobTitle, &ct.Email, &ct.Phone, &ct.IsPrimary, &ct.CreatedAt, &ct.UpdatedAt); err != nil {
			return nil, err
		}
		ct.CreatedAt = ct.CreatedAt.UTC()
		ct.UpdatedAt = ct.UpdatedAt.UTC()
		list = append(list, ct)
	}
	return list, rows.Err()
}

func (r *PGClientsRepository) FindPrimaryContacts(ctx context.Context, clientIDs []string) ([]CrmContact, error) {
	if len(clientIDs) == 0 {
		return []CrmContact{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, client_id, name, job_title, email, phone, is_primary, created_at, updated_at
		FROM crm_contacts
		WHERE client_id = ANY($1::uuid[]) AND is_primary = true
	`, clientIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanContacts(rows)
}

func (r *PGClientsRepository) FindContactsByClientID(ctx context.Context, clientID string) ([]CrmContact, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, client_id, name, job_title, email, phone, is_primary, created_at, updated_at
		FROM crm_contacts
		WHERE client_id = $1
		ORDER BY is_primary DESC, name ASC
	`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanContacts(rows)
}

func (r *PGClientsRepository) CreateClient(ctx context.Context, tenantID, branchID string, input CreateClientInput) (string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var clientID string
	err = tx.QueryRow(ctx, `
		INSERT INTO crm_clients (tenant_id, branch_id, name, tax_id, email, phone, address, city, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id
	`, tenantID, branchID, input.Name, input.TaxID, input.Email, input.Phone, input.Address, input.City, input.Notes).Scan(&clientID)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return "", httpx.NewError(http.StatusConflict, "TAX_ID_ALREADY_EXISTS", "Ya existe un cliente activo con ese identificador fiscal")
		}
		return "", err
	}

	for _, ct := range input.Contacts {
		if _, err := tx.Exec(ctx, `
			INSERT INTO crm_contacts (client_id, name, job_title, email, phone, is_primary)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, clientID, ct.Name, ct.JobTitle, ct.Email, ct.Phone, ct.IsPrimary); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return clientID, nil
}

func (r *PGClientsRepository) UpdateClient(ctx context.Context, id, tenantID string, input UpdateClientInput) error {
	sets := []string{"updated_at = $1"}
	args := []any{time.Now().UTC()}
	argIdx := 2
	add := func(col string, val any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", col, argIdx))
		args = append(args, val)
		argIdx++
	}
	if input.BranchID != nil {
		add("branch_id", *input.BranchID)
	}
	if input.Name != nil {
		add("name", *input.Name)
	}
	if input.TaxID.Set {
		add("tax_id", input.TaxID.Value)
	}
	if input.Email.Set {
		add("email", input.Email.Value)
	}
	if input.Phone.Set {
		add("phone", input.Phone.Value)
	}
	if input.Address.Set {
		add("address", input.Address.Value)
	}
	if input.City.Set {
		add("city", input.City.Value)
	}
	if input.Notes.Set {
		add("notes", input.Notes.Value)
	}

	args = append(args, id, tenantID)
	_, err := r.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE crm_clients SET %s WHERE id = $%d AND tenant_id = $%d
	`, strings.Join(sets, ", "), argIdx, argIdx+1), args...)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return httpx.NewError(http.StatusConflict, "TAX_ID_ALREADY_EXISTS", "Ya existe un cliente activo con ese identificador fiscal")
		}
		return err
	}
	return nil
}

func (r *PGClientsRepository) AddContact(ctx context.Context, clientID string, input ContactInput) (*CrmContact, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if input.IsPrimary {
		if _, err := tx.Exec(ctx, `
			UPDATE crm_contacts SET is_primary = false, updated_at = $1
			WHERE client_id = $2 AND is_primary = true
		`, time.Now().UTC(), clientID); err != nil {
			return nil, err
		}
	}

	var ct CrmContact
	if err := tx.QueryRow(ctx, `
		INSERT INTO crm_contacts (client_id, name, job_title, email, phone, is_primary)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, client_id, name, job_title, email, phone, is_primary, created_at, updated_at
	`, clientID, input.Name, input.JobTitle, input.Email, input.Phone, input.IsPrimary).
		Scan(&ct.ID, &ct.ClientID, &ct.Name, &ct.JobTitle, &ct.Email, &ct.Phone, &ct.IsPrimary, &ct.CreatedAt, &ct.UpdatedAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	ct.CreatedAt = ct.CreatedAt.UTC()
	ct.UpdatedAt = ct.UpdatedAt.UTC()
	return &ct, nil
}

func (r *PGClientsRepository) DeleteContact(ctx context.Context, clientID, contactID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM crm_contacts WHERE id = $1 AND client_id = $2`, contactID, clientID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

type ClientsService struct {
	repo ClientsRepository
}

func NewClientsService(repo ClientsRepository) *ClientsService {
	return &ClientsService{repo: repo}
}

func (s *ClientsService) ListClients(ctx context.Context, tenantID string, query ListClientsQuery) (*ListClientsResponse, error) {
	clients, meta, err := s.repo.ListClients(ctx, tenantID, query)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(clients))
	for i, c := range clients {
		ids[i] = c.ID
	}
	primaries, err := s.repo.FindPrimaryContacts(ctx, ids)
	if err != nil {
		return nil, err
	}
	primaryMap := make(map[string]*CrmContact, len(primaries))
	for i := range primaries {
		primaryMap[primaries[i].ClientID] = &primaries[i]
	}

	items := make([]ClientListItemResponse, len(clients))
	for i, c := range clients {
		items[i] = ClientListItemResponse{
			ClientResponse: c,
			PrimaryContact: primaryMap[c.ID],
		}
	}
	return &ListClientsResponse{Data: items, Meta: meta}, nil
}

func (s *ClientsService) GetClientByID(ctx context.Context, tenantID, id string) (*ClientDetailResponse, error) {
	client, err := s.findClientOrFail(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	contacts, err := s.repo.FindContactsByClientID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &ClientDetailResponse{ClientResponse: *client, Contacts: contacts}, nil
}

func (s *ClientsService) CreateClient(ctx context.Context, tenantID string, input CreateClientInput) (*ClientDetailResponse, error) {
	branch, err := s.resolveActiveBranch(ctx, tenantID, input.BranchID)
	if err != nil {
		return nil, err
	}
	id, err := s.repo.CreateClient(ctx, tenantID, branch.ID, input)
	if err != nil {
		return nil, err
	}
	return s.GetClientByID(ctx, tenantID, id)
}

func (s *ClientsService) UpdateClient(ctx context.Context, tenantID, id string, input UpdateClientInput) (*ClientDetailResponse, error) {
	if _, err := s.findClientOrFail(ctx, id, tenantID); err != nil {
		return nil, err
	}
	if input.BranchID != nil {
		branch, err := s.resolveActiveBranch(ctx, tenantID, input.BranchID)
		if err != nil {
			return nil, err
		}
		input.BranchID = &branch.ID
	}
	if err := s.repo.UpdateClient(ctx, id, tenantID, input); err != nil {
		return nil, err
	}
	return s.GetClientByID(ctx, tenantID, id)
}

func (s *ClientsService) AddContact(ctx context.Context, tenantID, clientID string, input ContactInput) (*CrmContact, error) {
	if _, err := s.findClientOrFail(ctx, clientID, tenantID); err != nil {
		return nil, err
	}
	return s.repo.AddContact(ctx, clientID, input)
}

func (s *ClientsService) DeleteContact(ctx context.Context, tenantID, clientID, contactID string) error {
	if _, err := s.findClientOrFail(ctx, clientID, tenantID); err != nil {
		return err
	}
	deleted, err := s.repo.DeleteContact(ctx, clientID, contactID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El contacto no existe")
	}
	return nil
}

func (s *ClientsService) findClientOrFail(ctx context.Context, id, tenantID string) (*ClientResponse, error) {
	c, err := s.repo.FindClientByID(ctx, id, tenantID)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El cliente no existe")
	}
	return c, nil
}

func (s *ClientsService) resolveActiveBranch(ctx context.Context, tenantID string, branchID *string) (*BranchStatus, error) {
	var branch *BranchStatus
	var err error
	if branchID != nil {
		branch, err = s.repo.FindBranchForTenant(ctx, *branchID, tenantID)
	} else {
		branch, err = s.repo.FindDefaultBranch(ctx, tenantID)
	}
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

type ClientsHandler struct {
	service *ClientsService
}

func NewClientsHandler(service *ClientsService) *ClientsHandler {
	return &ClientsHandler{service: service}
}

func (h *ClientsHandler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.With(sec.RequirePermissions("crm.clients.view")).Get("/crm/clients", h.listClients)
	r.With(sec.RequirePermissions("crm.clients.manage")).Post("/crm/clients", h.createClient)
	r.With(sec.RequirePermissions("crm.clients.view")).Get("/crm/clients/{id}", h.getClientByID)
	r.With(sec.RequirePermissions("crm.clients.manage")).Patch("/crm/clients/{id}", h.updateClient)
	r.With(sec.RequirePermissions("crm.clients.manage")).Post("/crm/clients/{id}/contacts", h.addContact)
	r.With(sec.RequirePermissions("crm.clients.manage")).Delete("/crm/clients/{id}/contacts/{contactId}", h.deleteContact)
}

type rawContact struct {
	Name      string                 `json:"name"`
	JobTitle  httpx.Optional[string] `json:"jobTitle"`
	Email     httpx.Optional[string] `json:"email"`
	Phone     httpx.Optional[string] `json:"phone"`
	IsPrimary bool                   `json:"isPrimary"`
}

func validateOptText(field string, opt httpx.Optional[string], max int, msg string, issues *[]httpx.ValidationIssue) httpx.Optional[string] {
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

func validateOptEmail(field string, opt httpx.Optional[string], issues *[]httpx.ValidationIssue) httpx.Optional[string] {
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

func parseContact(raw rawContact, prefix string, issues *[]httpx.ValidationIssue) ContactInput {
	name := strings.TrimSpace(raw.Name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 120 {
		*issues = append(*issues, httpx.ValidationIssue{Path: prefix + "name", Message: "El nombre del contacto debe tener entre 2 y 120 caracteres"})
	}
	jobTitle := validateOptText(prefix+"jobTitle", raw.JobTitle, 120, "El cargo no puede superar 120 caracteres", issues)
	email := validateOptEmail(prefix+"email", raw.Email, issues)
	phone := validateOptText(prefix+"phone", raw.Phone, 30, "El teléfono no puede superar 30 caracteres", issues)
	return ContactInput{
		Name:      name,
		JobTitle:  jobTitle.Value,
		Email:     email.Value,
		Phone:     phone.Value,
		IsPrimary: raw.IsPrimary,
	}
}

func parsePageLimit(r *http.Request, issues *[]httpx.ValidationIssue) (int, int) {
	q := r.URL.Query()
	page := 1
	if raw := q.Get("page"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "page", Message: "La página debe ser un entero positivo"})
		} else {
			page = v
		}
	}
	limit := 20
	if raw := q.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > 100 {
			*issues = append(*issues, httpx.ValidationIssue{Path: "limit", Message: "El límite debe estar entre 1 y 100"})
		} else {
			limit = v
		}
	}
	return page, limit
}

func (h *ClientsHandler) listClients(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	q := r.URL.Query()
	var issues []httpx.ValidationIssue

	branchID := q.Get("branchId")
	if branchID != "" {
		parsed, err := httpx.ParseUUID(branchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"})
		} else {
			branchID = parsed
		}
	}
	status := q.Get("status")
	if status != "" && status != "active" && status != "archived" {
		issues = append(issues, httpx.ValidationIssue{Path: "status", Message: "El estado debe ser 'active' o 'archived'"})
	}
	search := strings.TrimSpace(q.Get("search"))
	if utf8.RuneCountInString(search) > 100 {
		issues = append(issues, httpx.ValidationIssue{Path: "search", Message: "El término de búsqueda no puede superar 100 caracteres"})
	}
	page, limit := parsePageLimit(r, &issues)
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ListClients(r.Context(), authCtx.TenantID, ListClientsQuery{
		BranchID: branchID,
		Search:   search,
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

func (h *ClientsHandler) createClient(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		BranchID *string                `json:"branchId"`
		Name     string                 `json:"name"`
		TaxID    httpx.Optional[string] `json:"taxId"`
		Email    httpx.Optional[string] `json:"email"`
		Phone    httpx.Optional[string] `json:"phone"`
		Address  httpx.Optional[string] `json:"address"`
		City     httpx.Optional[string] `json:"city"`
		Notes    httpx.Optional[string] `json:"notes"`
		Contacts []rawContact           `json:"contacts"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	var branchID *string
	if body.BranchID != nil {
		id, err := httpx.ParseUUID(*body.BranchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"})
		} else {
			branchID = &id
		}
	}
	name := strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 150 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener entre 2 y 150 caracteres"})
	}
	taxID := validateOptText("taxId", body.TaxID, 30, "El identificador fiscal no puede superar 30 caracteres", &issues)
	email := validateOptEmail("email", body.Email, &issues)
	phone := validateOptText("phone", body.Phone, 30, "El teléfono no puede superar 30 caracteres", &issues)
	addr := validateOptText("address", body.Address, 255, "La dirección no puede superar 255 caracteres", &issues)
	city := validateOptText("city", body.City, 100, "La ciudad no puede superar 100 caracteres", &issues)
	notes := validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)

	contacts := make([]ContactInput, 0, len(body.Contacts))
	primaryCount := 0
	for i, raw := range body.Contacts {
		ct := parseContact(raw, fmt.Sprintf("contacts.%d.", i), &issues)
		if ct.IsPrimary {
			primaryCount++
		}
		contacts = append(contacts, ct)
	}
	if primaryCount > 1 {
		issues = append(issues, httpx.ValidationIssue{Path: "contacts", Message: "Solo un contacto puede ser principal"})
	}

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateClient(r.Context(), authCtx.TenantID, CreateClientInput{
		BranchID: branchID,
		Name:     name,
		TaxID:    taxID.Value,
		Email:    email.Value,
		Phone:    phone.Value,
		Address:  addr.Value,
		City:     city.Value,
		Notes:    notes.Value,
		Contacts: contacts,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *ClientsHandler) getClientByID(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetClientByID(r.Context(), authCtx.TenantID, id)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *ClientsHandler) updateClient(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		BranchID *string                `json:"branchId"`
		Name     *string                `json:"name"`
		TaxID    httpx.Optional[string] `json:"taxId"`
		Email    httpx.Optional[string] `json:"email"`
		Phone    httpx.Optional[string] `json:"phone"`
		Address  httpx.Optional[string] `json:"address"`
		City     httpx.Optional[string] `json:"city"`
		Notes    httpx.Optional[string] `json:"notes"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.BranchID == nil && body.Name == nil && !body.TaxID.Set && !body.Email.Set &&
		!body.Phone.Set && !body.Address.Set && !body.City.Set && !body.Notes.Set {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "", Message: "Debe enviar al menos un campo para actualizar"}))
		return
	}

	var issues []httpx.ValidationIssue
	var input UpdateClientInput
	if body.BranchID != nil {
		bid, err := httpx.ParseUUID(*body.BranchID, "El ID de la sucursal debe ser un UUID válido")
		if err != nil {
			issues = append(issues, httpx.ValidationIssue{Path: "branchId", Message: "El ID de la sucursal debe ser un UUID válido"})
		} else {
			input.BranchID = &bid
		}
	}
	if body.Name != nil {
		v := strings.TrimSpace(*body.Name)
		if n := utf8.RuneCountInString(v); n < 2 || n > 150 {
			issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener entre 2 y 150 caracteres"})
		} else {
			input.Name = &v
		}
	}
	input.TaxID = validateOptText("taxId", body.TaxID, 30, "El identificador fiscal no puede superar 30 caracteres", &issues)
	input.Email = validateOptEmail("email", body.Email, &issues)
	input.Phone = validateOptText("phone", body.Phone, 30, "El teléfono no puede superar 30 caracteres", &issues)
	input.Address = validateOptText("address", body.Address, 255, "La dirección no puede superar 255 caracteres", &issues)
	input.City = validateOptText("city", body.City, 100, "La ciudad no puede superar 100 caracteres", &issues)
	input.Notes = validateOptText("notes", body.Notes, 2000, "Las notas no pueden superar 2000 caracteres", &issues)

	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.UpdateClient(r.Context(), authCtx.TenantID, id, input)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *ClientsHandler) addContact(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	clientID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var raw rawContact
	if err := httpx.DecodeJSON(r, &raw, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	ct := parseContact(raw, "", &issues)
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}
	res, err := h.service.AddContact(r.Context(), authCtx.TenantID, clientID, ct)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *ClientsHandler) deleteContact(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	clientID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	contactID, err := httpx.ParseUUID(chi.URLParam(r, "contactId"), "El ID del contacto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteContact(r.Context(), authCtx.TenantID, clientID, contactID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}
