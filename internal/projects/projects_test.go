package projects

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"obraflow-back/internal/httpx"
)

type fakeProjectsRepo struct {
	deal     *DealRecord
	approved *ApprovedQuote
	project  *ProjectWithBudget
}

func (f *fakeProjectsRepo) FindDealForTenant(_ context.Context, _, _ string) (*DealRecord, error) {
	return f.deal, nil
}
func (f *fakeProjectsRepo) FindApprovedQuote(_ context.Context, _, _ string) (*ApprovedQuote, error) {
	return f.approved, nil
}
func (f *fakeProjectsRepo) ListProjects(_ context.Context, _ string) ([]ProjectResponse, error) {
	return nil, nil
}
func (f *fakeProjectsRepo) CreateDirectProject(_ context.Context, _ string, input CreateDirectProjectInput) (*ProjectResponse, error) {
	return &ProjectResponse{ID: "p-direct", Name: input.Name, Address: input.Address, ClientName: input.ClientName, Status: "active", Currency: "COP"}, nil
}
func (f *fakeProjectsRepo) FindProjectByID(_ context.Context, _, _ string) (*ProjectWithBudget, error) {
	return f.project, nil
}
func (f *fakeProjectsRepo) CreateProjectFromDeal(_ context.Context, _, dealID string, values CreateProjectValues, items []ApprovedQuoteItem) (*ProjectWithBudget, error) {
	bItems := make([]BudgetItemResponse, len(items))
	for i, it := range items {
		bItems[i] = BudgetItemResponse{
			ID:          "bi-" + it.ID,
			Position:    it.Position,
			Category:    it.Category,
			Description: it.Description,
			Unit:        it.Unit,
			Quantity:    it.Quantity,
			UnitPrice:   it.UnitPrice,
			TotalPrice:  it.TotalPrice,
		}
	}
	return &ProjectWithBudget{
		ProjectResponse: ProjectResponse{
			ID:               "p1",
			BranchID:         values.BranchID,
			ClientID:         values.ClientID,
			DealID:           &dealID,
			Code:             values.Code,
			Name:             values.Name,
			Status:           values.Status,
			Currency:         values.Currency,
			InitialBudget:    values.InitialBudget,
			BudgetItemsCount: len(bItems),
		},
		BudgetItems: bItems,
	}, nil
}

func TestProjectsService(t *testing.T) {
	var apiErr *httpx.ApiError
	existingProjectID := "p-existing"

	t.Run("rejects already converted deal with 409", func(t *testing.T) {
		svc := NewService(&fakeProjectsRepo{deal: &DealRecord{ID: "d1", ProjectID: &existingProjectID}})
		_, err := svc.ConvertDealToProject(context.Background(), "t1", "d1", ConvertDealInput{ProjectCode: "OBRA-1"})
		if !errors.As(err, &apiErr) || apiErr.Code != "DEAL_ALREADY_CONVERTED" {
			t.Fatalf("expected DEAL_ALREADY_CONVERTED, got %v", err)
		}
	})

	t.Run("rejects deal without approved quote with 400", func(t *testing.T) {
		svc := NewService(&fakeProjectsRepo{deal: &DealRecord{ID: "d1"}, approved: nil})
		_, err := svc.ConvertDealToProject(context.Background(), "t1", "d1", ConvertDealInput{ProjectCode: "OBRA-1"})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != "NO_APPROVED_QUOTE" {
			t.Fatalf("expected 400 NO_APPROVED_QUOTE, got %v", err)
		}
	})

	t.Run("converts deal with approved quote into project and marks deal won", func(t *testing.T) {
		svc := NewService(&fakeProjectsRepo{
			deal: &DealRecord{ID: "d1", BranchID: "b1", ClientID: "c1", Title: "Edificio"},
			approved: &ApprovedQuote{
				Currency: "USD",
				Total:    1463700,
				Items:    []ApprovedQuoteItem{{ID: "qi1", Position: 1, Category: "01", Description: "Desc", Unit: "ml", Quantity: 100, UnitPrice: 500, TotalPrice: 500}},
			},
		})
		res, err := svc.ConvertDealToProject(context.Background(), "t1", "d1", ConvertDealInput{ProjectCode: "OBRA-2026-001"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Deal.Stage != "won" || res.Project.BudgetItemsCount != 1 || res.Project.Name != "Edificio" {
			t.Fatalf("unexpected conversion result: %+v", res)
		}
	})
}
