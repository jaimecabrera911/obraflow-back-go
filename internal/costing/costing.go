package costing

import (
	"context"
	"errors"
	"io"
	"math"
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

type CostingChapterResponse struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	OrderIndex       int     `json:"orderIndex"`
	BaseCost         float64 `json:"baseCost"`
	ChangeOrdersCost float64 `json:"changeOrdersCost"`
	CurrentBudget    float64 `json:"currentBudget"`
	ActualSpent      float64 `json:"actualSpent"`
	Variance         float64 `json:"variance"`
	UtilizationPct   float64 `json:"utilizationPct"`
	Status           string  `json:"status"`
}

type ExpenseResponse struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"projectId"`
	ChapterID    *string   `json:"chapterId"`
	Concept      string    `json:"concept"`
	Category     string    `json:"category"`
	RegisteredBy string    `json:"registeredBy"`
	Amount       float64   `json:"amount"`
	ReceiptURL   string    `json:"receiptUrl"`
	Vendor       string    `json:"vendor"`
	Date         string    `json:"date"`
	Notes        *string   `json:"notes,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ExpenseReceiptResponse describe un comprobante binario almacenado en el servidor.
// El URL es una ruta protegida por JWT que el cliente debe descargar autenticado.
type ExpenseReceiptResponse struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"projectId"`
	URL         string    `json:"url"`
	ContentType string    `json:"contentType"`
	FileSize    int       `json:"fileSize"`
	CreatedAt   time.Time `json:"createdAt"`
}

type ExpenseReceiptFile struct {
	ContentType string
	Data        []byte
}

const maxExpenseReceiptBytes = 2 << 20

var allowedExpenseReceiptMIME = map[string]struct{}{
	"image/jpeg": {},
	"image/png":  {},
	"image/webp": {},
}

type ChangeOrderResponse struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"projectId"`
	ChapterID       *string    `json:"chapterId"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	CostAmount      float64    `json:"costAmount"`
	SaleAmount      float64    `json:"saleAmount"`
	Status          string     `json:"status"`
	RequestedBy     string     `json:"requestedBy"`
	ApprovedAt      *time.Time `json:"approvedAt,omitempty"`
	ClientSignature *string    `json:"clientSignature,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
}

type CostingSummaryResponse struct {
	TotalBudget    float64 `json:"totalBudget"`
	TotalSpent     float64 `json:"totalSpent"`
	Remaining      float64 `json:"remaining"`
	UtilizationPct float64 `json:"utilizationPct"`
}

type ProjectCostingResponse struct {
	ProjectID    string                   `json:"projectId"`
	Chapters     []CostingChapterResponse `json:"chapters"`
	Expenses     []ExpenseResponse        `json:"expenses"`
	ChangeOrders []ChangeOrderResponse    `json:"changeOrders"`
	Summary      CostingSummaryResponse   `json:"summary"`
}

type CreateChapterInput struct {
	Name       string  `json:"name"`
	BaseCost   float64 `json:"baseCost"`
	OrderIndex *int    `json:"orderIndex"`
}

type CreateExpenseInput struct {
	ChapterID    *string `json:"chapterId"`
	Concept      string  `json:"concept"`
	Category     string  `json:"category"`
	RegisteredBy string  `json:"registeredBy"`
	Amount       float64 `json:"amount"`
	ReceiptURL   string  `json:"receiptUrl"`
	Vendor       string  `json:"vendor"`
	Date         string  `json:"date"`
	Notes        *string `json:"notes"`
}

type CreateChangeOrderInput struct {
	ChapterID   *string `json:"chapterId"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	CostAmount  float64 `json:"costAmount"`
	SaleAmount  float64 `json:"saleAmount"`
	RequestedBy string  `json:"requestedBy"`
}

type Repository interface {
	ProjectExists(ctx context.Context, tenantID, projectID string) (bool, error)
	ChapterExists(ctx context.Context, tenantID, projectID, chapterID string) (bool, error)
	ListChapters(ctx context.Context, tenantID, projectID string) ([]CostingChapterResponse, error)
	ListExpenses(ctx context.Context, tenantID, projectID string) ([]ExpenseResponse, error)
	ListChangeOrders(ctx context.Context, tenantID, projectID string) ([]ChangeOrderResponse, error)
	CreateChapter(ctx context.Context, tenantID, projectID string, input CreateChapterInput) (*CostingChapterResponse, error)
	CreateExpense(ctx context.Context, tenantID, projectID, userID string, input CreateExpenseInput) (*ExpenseResponse, error)
	UpdateExpense(ctx context.Context, tenantID, projectID, expenseID string, input CreateExpenseInput) (*ExpenseResponse, error)
	DeleteExpense(ctx context.Context, tenantID, projectID, expenseID string) (bool, error)
	CreateExpenseReceipt(ctx context.Context, tenantID, projectID, userID, contentType string, data []byte) (*ExpenseReceiptResponse, error)
	FindExpenseReceiptFile(ctx context.Context, tenantID, projectID, receiptID string) (*ExpenseReceiptFile, error)
	CreateChangeOrder(ctx context.Context, tenantID, projectID, userID string, input CreateChangeOrderInput) (*ChangeOrderResponse, error)
	UpdateChangeOrderStatus(ctx context.Context, tenantID, projectID, changeOrderID, status string, signature *string) (*ChangeOrderResponse, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) ProjectExists(ctx context.Context, tenantID, projectID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND tenant_id = $2)`, projectID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGRepository) ChapterExists(ctx context.Context, tenantID, projectID, chapterID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project_costing_chapters WHERE id = $1 AND project_id = $2 AND tenant_id = $3)`, chapterID, projectID, tenantID).Scan(&exists)
	return exists, err
}

func (r *PGRepository) ListChapters(ctx context.Context, tenantID, projectID string) ([]CostingChapterResponse, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, order_index, base_cost
		FROM project_costing_chapters
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY order_index ASC, created_at ASC
	`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	chapters := make([]CostingChapterResponse, 0)
	for rows.Next() {
		var ch CostingChapterResponse
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.OrderIndex, &ch.BaseCost); err != nil {
			return nil, err
		}
		chapters = append(chapters, ch)
	}
	return chapters, rows.Err()
}

func (r *PGRepository) ListExpenses(ctx context.Context, tenantID, projectID string) ([]ExpenseResponse, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, project_id, chapter_id, concept, category, registered_by, amount, receipt_url, vendor, expense_date, notes, created_at
		FROM project_expenses
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at DESC
	`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	expenses := make([]ExpenseResponse, 0)
	for rows.Next() {
		var e ExpenseResponse
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.ChapterID, &e.Concept, &e.Category, &e.RegisteredBy, &e.Amount, &e.ReceiptURL, &e.Vendor, &e.Date, &e.Notes, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.CreatedAt = e.CreatedAt.UTC()
		expenses = append(expenses, e)
	}
	return expenses, rows.Err()
}

func (r *PGRepository) ListChangeOrders(ctx context.Context, tenantID, projectID string) ([]ChangeOrderResponse, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, project_id, chapter_id, title, description, cost_amount, sale_amount, status, requested_by, approved_at, client_signature, created_at
		FROM project_change_orders
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at DESC
	`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ChangeOrderResponse, 0)
	for rows.Next() {
		var co ChangeOrderResponse
		if err := rows.Scan(&co.ID, &co.ProjectID, &co.ChapterID, &co.Title, &co.Description, &co.CostAmount, &co.SaleAmount, &co.Status, &co.RequestedBy, &co.ApprovedAt, &co.ClientSignature, &co.CreatedAt); err != nil {
			return nil, err
		}
		co.ApprovedAt = httpx.UTCPtr(co.ApprovedAt)
		co.CreatedAt = co.CreatedAt.UTC()
		items = append(items, co)
	}
	return items, rows.Err()
}

func (r *PGRepository) CreateChapter(ctx context.Context, tenantID, projectID string, input CreateChapterInput) (*CostingChapterResponse, error) {
	orderIndex := 0
	if input.OrderIndex != nil {
		orderIndex = *input.OrderIndex
	} else {
		_ = r.pool.QueryRow(ctx, `SELECT COALESCE(MAX(order_index), 0) + 1 FROM project_costing_chapters WHERE tenant_id = $1 AND project_id = $2`, tenantID, projectID).Scan(&orderIndex)
	}

	var ch CostingChapterResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_costing_chapters (tenant_id, project_id, order_index, name, base_cost)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, name, order_index, base_cost
	`, tenantID, projectID, orderIndex, input.Name, input.BaseCost).Scan(&ch.ID, &ch.Name, &ch.OrderIndex, &ch.BaseCost)
	if err != nil {
		return nil, err
	}
	ch.CurrentBudget = ch.BaseCost
	ch.Variance = ch.BaseCost
	ch.Status = "normal"
	return &ch, nil
}

func (r *PGRepository) CreateExpense(ctx context.Context, tenantID, projectID, userID string, input CreateExpenseInput) (*ExpenseResponse, error) {
	var createdBy *string
	if userID != "" {
		createdBy = &userID
	}
	var e ExpenseResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_expenses (tenant_id, project_id, chapter_id, concept, category, registered_by, amount, receipt_url, vendor, expense_date, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id, project_id, chapter_id, concept, category, registered_by, amount, receipt_url, vendor, expense_date, notes, created_at
	`, tenantID, projectID, input.ChapterID, input.Concept, input.Category, input.RegisteredBy, input.Amount, input.ReceiptURL, input.Vendor, input.Date, input.Notes, createdBy).
		Scan(&e.ID, &e.ProjectID, &e.ChapterID, &e.Concept, &e.Category, &e.RegisteredBy, &e.Amount, &e.ReceiptURL, &e.Vendor, &e.Date, &e.Notes, &e.CreatedAt)
	if err != nil {
		return nil, err
	}
	e.CreatedAt = e.CreatedAt.UTC()
	return &e, nil
}

func (r *PGRepository) UpdateExpense(ctx context.Context, tenantID, projectID, expenseID string, input CreateExpenseInput) (*ExpenseResponse, error) {
	var e ExpenseResponse
	err := r.pool.QueryRow(ctx, `
		UPDATE project_expenses
		SET chapter_id = $4, concept = $5, category = $6, amount = $7,
		    receipt_url = $8, vendor = $9, expense_date = $10, notes = $11
		WHERE id = $1 AND project_id = $2 AND tenant_id = $3
		RETURNING id, project_id, chapter_id, concept, category, registered_by, amount, receipt_url, vendor, expense_date, notes, created_at
	`, expenseID, projectID, tenantID, input.ChapterID, input.Concept, input.Category, input.Amount, input.ReceiptURL, input.Vendor, input.Date, input.Notes).
		Scan(&e.ID, &e.ProjectID, &e.ChapterID, &e.Concept, &e.Category, &e.RegisteredBy, &e.Amount, &e.ReceiptURL, &e.Vendor, &e.Date, &e.Notes, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.CreatedAt = e.CreatedAt.UTC()
	return &e, nil
}

func (r *PGRepository) DeleteExpense(ctx context.Context, tenantID, projectID, expenseID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM project_expenses
		WHERE id = $1 AND project_id = $2 AND tenant_id = $3
	`, expenseID, projectID, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (r *PGRepository) CreateExpenseReceipt(ctx context.Context, tenantID, projectID, userID, contentType string, data []byte) (*ExpenseReceiptResponse, error) {
	var receipt ExpenseReceiptResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_expense_receipts (tenant_id, project_id, content_type, file_size, image_data, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, project_id, content_type, file_size, created_at
	`, tenantID, projectID, contentType, len(data), data, userID, time.Now().UTC()).
		Scan(&receipt.ID, &receipt.ProjectID, &receipt.ContentType, &receipt.FileSize, &receipt.CreatedAt)
	if err != nil {
		return nil, err
	}
	receipt.URL = "/crm/projects/" + projectID + "/expense-receipts/" + receipt.ID + "/file"
	receipt.CreatedAt = receipt.CreatedAt.UTC()
	return &receipt, nil
}

func (r *PGRepository) FindExpenseReceiptFile(ctx context.Context, tenantID, projectID, receiptID string) (*ExpenseReceiptFile, error) {
	var file ExpenseReceiptFile
	err := r.pool.QueryRow(ctx, `
		SELECT content_type, image_data
		FROM project_expense_receipts
		WHERE id = $1 AND project_id = $2 AND tenant_id = $3
	`, receiptID, projectID, tenantID).Scan(&file.ContentType, &file.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &file, nil
}

func (r *PGRepository) CreateChangeOrder(ctx context.Context, tenantID, projectID, userID string, input CreateChangeOrderInput) (*ChangeOrderResponse, error) {
	var createdBy *string
	if userID != "" {
		createdBy = &userID
	}
	var co ChangeOrderResponse
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_change_orders (tenant_id, project_id, chapter_id, title, description, cost_amount, sale_amount, status, requested_by, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'pending_signature', $8, $9)
		RETURNING id, project_id, chapter_id, title, description, cost_amount, sale_amount, status, requested_by, approved_at, client_signature, created_at
	`, tenantID, projectID, input.ChapterID, input.Title, input.Description, input.CostAmount, input.SaleAmount, input.RequestedBy, createdBy).
		Scan(&co.ID, &co.ProjectID, &co.ChapterID, &co.Title, &co.Description, &co.CostAmount, &co.SaleAmount, &co.Status, &co.RequestedBy, &co.ApprovedAt, &co.ClientSignature, &co.CreatedAt)
	if err != nil {
		return nil, err
	}
	co.ApprovedAt = httpx.UTCPtr(co.ApprovedAt)
	co.CreatedAt = co.CreatedAt.UTC()
	return &co, nil
}

func (r *PGRepository) UpdateChangeOrderStatus(ctx context.Context, tenantID, projectID, changeOrderID, status string, signature *string) (*ChangeOrderResponse, error) {
	var co ChangeOrderResponse
	var err error
	if status == "approved" {
		err = r.pool.QueryRow(ctx, `
			UPDATE project_change_orders
			SET status = 'approved', approved_at = now(), client_signature = COALESCE($4, client_signature), updated_at = now()
			WHERE id = $1 AND project_id = $2 AND tenant_id = $3
			RETURNING id, project_id, chapter_id, title, description, cost_amount, sale_amount, status, requested_by, approved_at, client_signature, created_at
		`, changeOrderID, projectID, tenantID, signature).
			Scan(&co.ID, &co.ProjectID, &co.ChapterID, &co.Title, &co.Description, &co.CostAmount, &co.SaleAmount, &co.Status, &co.RequestedBy, &co.ApprovedAt, &co.ClientSignature, &co.CreatedAt)
	} else {
		err = r.pool.QueryRow(ctx, `
			UPDATE project_change_orders
			SET status = $4, updated_at = now()
			WHERE id = $1 AND project_id = $2 AND tenant_id = $3
			RETURNING id, project_id, chapter_id, title, description, cost_amount, sale_amount, status, requested_by, approved_at, client_signature, created_at
		`, changeOrderID, project_idOr(projectID), tenantID, status).
			Scan(&co.ID, &co.ProjectID, &co.ChapterID, &co.Title, &co.Description, &co.CostAmount, &co.SaleAmount, &co.Status, &co.RequestedBy, &co.ApprovedAt, &co.ClientSignature, &co.CreatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	co.ApprovedAt = httpx.UTCPtr(co.ApprovedAt)
	co.CreatedAt = co.CreatedAt.UTC()
	return &co, nil
}

func project_idOr(s string) string { return s }

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func utilizationStatus(pct float64) string {
	if pct >= 100 {
		return "danger"
	}
	if pct >= 85 {
		return "warning"
	}
	return "normal"
}

func (s *Service) GetProjectCosting(ctx context.Context, tenantID, projectID string) (*ProjectCostingResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}

	chapters, err := s.repo.ListChapters(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	expenses, err := s.repo.ListExpenses(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	changeOrders, err := s.repo.ListChangeOrders(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}

	spentByChapter := make(map[string]float64)
	var unallocatedSpent float64
	for _, exp := range expenses {
		if exp.ChapterID != nil && *exp.ChapterID != "" {
			spentByChapter[*exp.ChapterID] += exp.Amount
		} else {
			unallocatedSpent += exp.Amount
		}
	}

	coByChapter := make(map[string]float64)
	var unallocatedCO float64
	for _, co := range changeOrders {
		if co.Status != "approved" {
			continue
		}
		if co.ChapterID != nil && *co.ChapterID != "" {
			coByChapter[*co.ChapterID] += co.CostAmount
		} else {
			unallocatedCO += co.CostAmount
		}
	}

	var totalBudget, totalSpent float64
	for i := range chapters {
		ch := &chapters[i]
		ch.ChangeOrdersCost = round2(coByChapter[ch.ID])
		ch.CurrentBudget = round2(ch.BaseCost + ch.ChangeOrdersCost)
		ch.ActualSpent = round2(spentByChapter[ch.ID])
		ch.Variance = round2(ch.CurrentBudget - ch.ActualSpent)
		if ch.CurrentBudget > 0 {
			ch.UtilizationPct = round2((ch.ActualSpent / ch.CurrentBudget) * 100)
		}
		ch.Status = utilizationStatus(ch.UtilizationPct)

		totalBudget += ch.CurrentBudget
		totalSpent += ch.ActualSpent
	}

	totalBudget = round2(totalBudget + unallocatedCO)
	totalSpent = round2(totalSpent + unallocatedSpent)
	remaining := round2(totalBudget - totalSpent)
	var utilPct float64
	if totalBudget > 0 {
		utilPct = round2((totalSpent / totalBudget) * 100)
	}

	return &ProjectCostingResponse{
		ProjectID:    projectID,
		Chapters:     chapters,
		Expenses:     expenses,
		ChangeOrders: changeOrders,
		Summary: CostingSummaryResponse{
			TotalBudget:    totalBudget,
			TotalSpent:     totalSpent,
			Remaining:      remaining,
			UtilizationPct: utilPct,
		},
	}, nil
}

func (s *Service) CreateChapter(ctx context.Context, tenantID, projectID string, input CreateChapterInput) (*CostingChapterResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El nombre de la sección es obligatorio")
	}
	if input.BaseCost < 0 {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El presupuesto base debe ser mayor o igual a cero")
	}
	input.Name = name
	return s.repo.CreateChapter(ctx, tenantID, projectID, input)
}

var validExpenseCategories = map[string]struct{}{
	"material":    {},
	"labor":       {},
	"equipment":   {},
	"subcontract": {},
}

func (s *Service) normalizeExpenseInput(ctx context.Context, tenantID, projectID string, input CreateExpenseInput) (CreateExpenseInput, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return input, err
	}
	if !exists {
		return input, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}

	input.Concept = strings.TrimSpace(input.Concept)
	input.ReceiptURL = strings.TrimSpace(input.ReceiptURL)
	input.Vendor = strings.TrimSpace(input.Vendor)
	input.RegisteredBy = strings.TrimSpace(input.RegisteredBy)
	input.Date = strings.TrimSpace(input.Date)

	if input.ReceiptURL == "" {
		return input, httpx.NewError(http.StatusBadRequest, "RECEIPT_REQUIRED", "Es obligatorio adjuntar la fotografía del comprobante o factura (RN-003)")
	}
	if input.Amount <= 0 {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El monto del gasto debe ser mayor a cero")
	}
	if input.Concept == "" {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El concepto del gasto es obligatorio")
	}
	if _, ok := validExpenseCategories[input.Category]; !ok {
		return input, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "Categoría de gasto inválida")
	}
	if input.Vendor == "" {
		input.Vendor = "Proveedor Local"
	}
	if input.RegisteredBy == "" {
		input.RegisteredBy = "Usuario"
	}
	if input.Date == "" {
		input.Date = time.Now().UTC().Format("2006-01-02")
	}
	if input.ChapterID != nil && strings.TrimSpace(*input.ChapterID) != "" {
		chID := strings.TrimSpace(*input.ChapterID)
		chExists, err := s.repo.ChapterExists(ctx, tenantID, projectID, chID)
		if err != nil {
			return input, err
		}
		if !chExists {
			input.ChapterID = nil
		} else {
			input.ChapterID = &chID
		}
	} else {
		input.ChapterID = nil
	}

	return input, nil
}

func (s *Service) CreateExpense(ctx context.Context, tenantID, projectID, userID string, input CreateExpenseInput) (*ExpenseResponse, error) {
	normalized, err := s.normalizeExpenseInput(ctx, tenantID, projectID, input)
	if err != nil {
		return nil, err
	}
	return s.repo.CreateExpense(ctx, tenantID, projectID, userID, normalized)
}

func (s *Service) UpdateExpense(ctx context.Context, tenantID, projectID, expenseID string, input CreateExpenseInput) (*ExpenseResponse, error) {
	normalized, err := s.normalizeExpenseInput(ctx, tenantID, projectID, input)
	if err != nil {
		return nil, err
	}
	updated, err := s.repo.UpdateExpense(ctx, tenantID, projectID, expenseID, normalized)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Gasto no encontrado")
	}
	return updated, nil
}

func (s *Service) DeleteExpense(ctx context.Context, tenantID, projectID, expenseID string) error {
	deleted, err := s.repo.DeleteExpense(ctx, tenantID, projectID, expenseID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Gasto no encontrado")
	}
	return nil
}

func (s *Service) UploadExpenseReceipt(ctx context.Context, tenantID, projectID, userID, contentType string, data []byte) (*ExpenseReceiptResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}
	return s.repo.CreateExpenseReceipt(ctx, tenantID, projectID, userID, contentType, data)
}

func (s *Service) GetExpenseReceiptFile(ctx context.Context, tenantID, projectID, receiptID string) (*ExpenseReceiptFile, error) {
	file, err := s.repo.FindExpenseReceiptFile(ctx, tenantID, projectID, receiptID)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El comprobante no existe")
	}
	return file, nil
}

func (s *Service) CreateChangeOrder(ctx context.Context, tenantID, projectID, userID string, input CreateChangeOrderInput) (*ChangeOrderResponse, error) {
	exists, err := s.repo.ProjectExists(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Proyecto no encontrado")
	}

	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	input.RequestedBy = strings.TrimSpace(input.RequestedBy)

	if input.Title == "" {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El título de la orden de cambio es obligatorio")
	}
	if input.SaleAmount <= 0 {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El valor de venta al cliente debe ser mayor a cero")
	}
	if input.CostAmount < 0 {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El costo estimado no puede ser negativo")
	}
	if input.Description == "" {
		input.Description = "Modificación o adicional solicitado en obra."
	}
	if input.RequestedBy == "" {
		input.RequestedBy = "Usuario"
	}
	if input.ChapterID != nil && strings.TrimSpace(*input.ChapterID) != "" {
		chID := strings.TrimSpace(*input.ChapterID)
		chExists, err := s.repo.ChapterExists(ctx, tenantID, projectID, chID)
		if err != nil {
			return nil, err
		}
		if !chExists {
			input.ChapterID = nil
		} else {
			input.ChapterID = &chID
		}
	} else {
		input.ChapterID = nil
	}

	return s.repo.CreateChangeOrder(ctx, tenantID, projectID, userID, input)
}

func (s *Service) UpdateChangeOrderStatus(ctx context.Context, tenantID, projectID, changeOrderID, status string, signature *string) (*ChangeOrderResponse, error) {
	co, err := s.repo.UpdateChangeOrderStatus(ctx, tenantID, projectID, changeOrderID, status, signature)
	if err != nil {
		return nil, err
	}
	if co == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Orden de cambio no encontrada")
	}
	return co, nil
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security) {
	r.Route("/crm/projects/{id}", func(r chi.Router) {
		r.With(sec.RequirePermissions("projects.view")).Get("/costing", h.getCosting)
		r.With(sec.RequirePermissions("projects.create")).Post("/chapters", h.createChapter)
		r.With(sec.RequirePermissions("projects.view")).Post("/expenses", h.createExpense)
		r.With(sec.RequirePermissions("projects.create")).Put("/expenses/{expenseId}", h.updateExpense)
		r.With(sec.RequirePermissions("projects.create")).Delete("/expenses/{expenseId}", h.deleteExpense)
		r.With(sec.RequirePermissions("projects.view")).Post("/expense-receipts", h.uploadExpenseReceipt)
		r.With(sec.RequirePermissions("projects.view")).Get("/expense-receipts/{receiptId}/file", h.getExpenseReceiptFile)
		r.With(sec.RequirePermissions("projects.create")).Post("/change-orders", h.createChangeOrder)
		r.With(sec.RequirePermissions("projects.create")).Post("/change-orders/{changeOrderId}/approve", h.approveChangeOrder)
		r.With(sec.RequirePermissions("projects.create")).Post("/change-orders/{changeOrderId}/reject", h.rejectChangeOrder)
	})
}

func (h *Handler) getCosting(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.GetProjectCosting(r.Context(), authCtx.TenantID, projectID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) createChapter(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body CreateChapterInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.CreateChapter(r.Context(), authCtx.TenantID, projectID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) createExpense(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body CreateExpenseInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.CreateExpense(r.Context(), authCtx.TenantID, projectID, authCtx.UserID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) updateExpense(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	expenseID, err := httpx.ParseUUID(chi.URLParam(r, "expenseId"), "El ID del gasto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body CreateExpenseInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.UpdateExpense(r.Context(), authCtx.TenantID, projectID, expenseID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) deleteExpense(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	expenseID, err := httpx.ParseUUID(chi.URLParam(r, "expenseId"), "El ID del gasto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.DeleteExpense(r.Context(), authCtx.TenantID, projectID, expenseID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) uploadExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxExpenseReceiptBytes+128*1024)
	if err := r.ParseMultipartForm(maxExpenseReceiptBytes + 128*1024); err != nil {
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
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen del comprobante es obligatoria (RN-003)"}))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxExpenseReceiptBytes+1))
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "No se pudo leer la imagen"}))
		return
	}
	if len(data) == 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen está vacía"}))
		return
	}
	if len(data) > maxExpenseReceiptBytes {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "La imagen no puede superar 2 MB"}))
		return
	}

	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	mime := http.DetectContentType(data[:sniffLen])
	if _, ok := allowedExpenseReceiptMIME[mime]; !ok {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "file", Message: "Formato no válido; solo JPEG, PNG o WebP"}))
		return
	}

	res, err := h.service.UploadExpenseReceipt(r.Context(), authCtx.TenantID, projectID, authCtx.UserID, mime, data)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) getExpenseReceiptFile(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	receiptID, err := httpx.ParseUUID(chi.URLParam(r, "receiptId"), "El ID del comprobante debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	file, err := h.service.GetExpenseReceiptFile(r.Context(), authCtx.TenantID, projectID, receiptID)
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

func (h *Handler) createChangeOrder(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body CreateChangeOrderInput
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.CreateChangeOrder(r.Context(), authCtx.TenantID, projectID, authCtx.UserID, body)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) approveChangeOrder(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	coID, err := httpx.ParseUUID(chi.URLParam(r, "changeOrderId"), "El ID de la orden de cambio debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	var body struct {
		ClientSignature *string `json:"clientSignature"`
	}
	_ = httpx.DecodeJSON(r, &body, false)
	res, err := h.service.UpdateChangeOrderStatus(r.Context(), authCtx.TenantID, projectID, coID, "approved", body.ClientSignature)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) rejectChangeOrder(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	projectID, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID del proyecto debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	coID, err := httpx.ParseUUID(chi.URLParam(r, "changeOrderId"), "El ID de la orden de cambio debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	res, err := h.service.UpdateChangeOrderStatus(r.Context(), authCtx.TenantID, projectID, coID, "rejected", nil)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
