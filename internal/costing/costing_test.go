package costing

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"obraflow-back/internal/httpx"
)

type fakeCostingRepo struct {
	projectExists bool
	chapterExists bool
	chapters      []CostingChapterResponse
	expenses      []ExpenseResponse
	changeOrders  []ChangeOrderResponse
}

func (f *fakeCostingRepo) ProjectExists(_ context.Context, _, _ string) (bool, error) {
	return f.projectExists, nil
}
func (f *fakeCostingRepo) ChapterExists(_ context.Context, _, _, _ string) (bool, error) {
	return f.chapterExists, nil
}
func (f *fakeCostingRepo) ListChapters(_ context.Context, _, _ string) ([]CostingChapterResponse, error) {
	return f.chapters, nil
}
func (f *fakeCostingRepo) ListExpenses(_ context.Context, _, _ string) ([]ExpenseResponse, error) {
	return f.expenses, nil
}
func (f *fakeCostingRepo) ListChangeOrders(_ context.Context, _, _ string) ([]ChangeOrderResponse, error) {
	return f.changeOrders, nil
}
func (f *fakeCostingRepo) CreateChapter(_ context.Context, _, _ string, input CreateChapterInput) (*CostingChapterResponse, error) {
	return &CostingChapterResponse{
		ID:            "ch-new",
		Name:          input.Name,
		OrderIndex:    1,
		BaseCost:      input.BaseCost,
		CurrentBudget: input.BaseCost,
		Variance:      input.BaseCost,
		Status:        "normal",
	}, nil
}
func (f *fakeCostingRepo) CreateExpense(_ context.Context, _, projectID, _ string, input CreateExpenseInput) (*ExpenseResponse, error) {
	return &ExpenseResponse{
		ID:           "exp-new",
		ProjectID:    projectID,
		ChapterID:    input.ChapterID,
		Concept:      input.Concept,
		Category:     input.Category,
		RegisteredBy: input.RegisteredBy,
		Amount:       input.Amount,
		ReceiptURL:   input.ReceiptURL,
		Vendor:       input.Vendor,
		Date:         input.Date,
		CreatedAt:    time.Now().UTC(),
	}, nil
}
func (f *fakeCostingRepo) UpdateExpense(_ context.Context, _, projectID, expenseID string, input CreateExpenseInput) (*ExpenseResponse, error) {
	return &ExpenseResponse{
		ID:           expenseID,
		ProjectID:    projectID,
		ChapterID:    input.ChapterID,
		Concept:      input.Concept,
		Category:     input.Category,
		RegisteredBy: input.RegisteredBy,
		Amount:       input.Amount,
		ReceiptURL:   input.ReceiptURL,
		Vendor:       input.Vendor,
		Date:         input.Date,
		CreatedAt:    time.Now().UTC(),
	}, nil
}
func (f *fakeCostingRepo) DeleteExpense(_ context.Context, _, _, _ string) (bool, error) {
	return f.projectExists, nil
}
func (f *fakeCostingRepo) CreateExpenseReceipt(_ context.Context, _, projectID, _, contentType string, data []byte) (*ExpenseReceiptResponse, error) {
	return &ExpenseReceiptResponse{
		ID:          "receipt-1",
		ProjectID:   projectID,
		URL:         "/crm/projects/" + projectID + "/expense-receipts/receipt-1/file",
		ContentType: contentType,
		FileSize:    len(data),
		CreatedAt:   time.Now().UTC(),
	}, nil
}
func (f *fakeCostingRepo) FindExpenseReceiptFile(_ context.Context, _, _, _ string) (*ExpenseReceiptFile, error) {
	return &ExpenseReceiptFile{ContentType: "image/jpeg", Data: []byte("jpeg-bytes")}, nil
}
func (f *fakeCostingRepo) CreateChangeOrder(_ context.Context, _, projectID, _ string, input CreateChangeOrderInput) (*ChangeOrderResponse, error) {
	return &ChangeOrderResponse{
		ID:          "co-new",
		ProjectID:   projectID,
		ChapterID:   input.ChapterID,
		Title:       input.Title,
		Description: input.Description,
		CostAmount:  input.CostAmount,
		SaleAmount:  input.SaleAmount,
		Status:      "pending_signature",
		RequestedBy: input.RequestedBy,
		CreatedAt:   time.Now().UTC(),
	}, nil
}
func (f *fakeCostingRepo) UpdateChangeOrderStatus(_ context.Context, _, projectID, coID, status string, sig *string) (*ChangeOrderResponse, error) {
	return &ChangeOrderResponse{
		ID:              coID,
		ProjectID:       projectID,
		Title:           "Adicional",
		Status:          status,
		ClientSignature: sig,
		CreatedAt:       time.Now().UTC(),
	}, nil
}

func TestCostingService(t *testing.T) {
	var apiErr *httpx.ApiError
	chID := "ch-1"

	t.Run("computes costing summary and chapter statuses", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{
			projectExists: true,
			chapters: []CostingChapterResponse{
				{ID: chID, Name: "Demoliciones", OrderIndex: 1, BaseCost: 1000},
			},
			expenses: []ExpenseResponse{
				{ID: "e1", ChapterID: &chID, Amount: 900},
			},
			changeOrders: []ChangeOrderResponse{
				{ID: "co1", ChapterID: &chID, CostAmount: 200, Status: "approved"},
				{ID: "co2", ChapterID: &chID, CostAmount: 500, Status: "pending_signature"},
			},
		})
		res, err := svc.GetProjectCosting(context.Background(), "t1", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Summary.TotalBudget != 1200 || res.Summary.TotalSpent != 900 || res.Summary.Remaining != 300 || res.Summary.UtilizationPct != 75 {
			t.Fatalf("unexpected summary: %+v", res.Summary)
		}
		if res.Chapters[0].Status != "normal" || res.Chapters[0].ChangeOrdersCost != 200 {
			t.Fatalf("unexpected chapter: %+v", res.Chapters[0])
		}
	})

	t.Run("rejects expense without receipt photo (RN-003)", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true})
		_, err := svc.CreateExpense(context.Background(), "t1", "p1", "u1", CreateExpenseInput{
			Concept:  "Cemento",
			Category: "material",
			Amount:   50000,
		})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != "RECEIPT_REQUIRED" {
			t.Fatalf("expected 400 RECEIPT_REQUIRED, got %v", err)
		}
	})

	t.Run("creates valid expense", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true, chapterExists: true})
		res, err := svc.CreateExpense(context.Background(), "t1", "p1", "u1", CreateExpenseInput{
			ChapterID:  &chID,
			Concept:    "Cemento",
			Category:   "material",
			Amount:     50000,
			ReceiptURL: "data:image/jpeg;base64,abc",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Amount != 50000 || res.Vendor != "Proveedor Local" {
			t.Fatalf("unexpected expense: %+v", res)
		}
	})

	t.Run("updates valid expense", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true, chapterExists: true})
		res, err := svc.UpdateExpense(context.Background(), "t1", "p1", "exp-1", CreateExpenseInput{
			ChapterID:  &chID,
			Concept:    "Cemento corregido",
			Category:   "material",
			Amount:     60000,
			ReceiptURL: "data:image/jpeg;base64,abc",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.ID != "exp-1" || res.Concept != "Cemento corregido" || res.Amount != 60000 {
			t.Fatalf("unexpected updated expense: %+v", res)
		}
	})

	t.Run("rejects expense update without receipt photo (RN-003)", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true})
		_, err := svc.UpdateExpense(context.Background(), "t1", "p1", "exp-1", CreateExpenseInput{
			Concept:  "Cemento",
			Category: "material",
			Amount:   50000,
		})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != "RECEIPT_REQUIRED" {
			t.Fatalf("expected 400 RECEIPT_REQUIRED, got %v", err)
		}
	})

	t.Run("deletes existing expense", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true})
		if err := svc.DeleteExpense(context.Background(), "t1", "p1", "exp-1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("returns not found when deleting missing expense", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: false})
		err := svc.DeleteExpense(context.Background(), "t1", "p1", "exp-missing")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound || apiErr.Code != "NOT_FOUND" {
			t.Fatalf("expected 404 NOT_FOUND, got %v", err)
		}
	})

	t.Run("uploads expense receipt with protected URL", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true})
		res, err := svc.UploadExpenseReceipt(context.Background(), "t1", "p1", "u1", "image/jpeg", []byte("jpeg-bytes"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.URL != "/crm/projects/p1/expense-receipts/receipt-1/file" || res.FileSize == 0 {
			t.Fatalf("unexpected receipt response: %+v", res)
		}
	})

	t.Run("rejects receipt upload for missing project", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: false})
		_, err := svc.UploadExpenseReceipt(context.Background(), "t1", "p1", "u1", "image/jpeg", []byte("jpeg-bytes"))
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			t.Fatalf("expected 404 NOT_FOUND, got %v", err)
		}
	})

	t.Run("returns receipt file bytes", func(t *testing.T) {
		svc := NewService(&fakeCostingRepo{projectExists: true})
		file, err := svc.GetExpenseReceiptFile(context.Background(), "t1", "p1", "receipt-1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if file.ContentType != "image/jpeg" || string(file.Data) != "jpeg-bytes" {
			t.Fatalf("unexpected receipt file: %+v", file)
		}
	})
}
