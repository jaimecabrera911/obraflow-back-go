package budgets

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"obraflow-back/internal/middleware"
)

type fakeRepo struct {
	dealExists bool
	budget     *BudgetResponse
	deleted    bool
	lastCreate SaveBudgetInput
	lastUpdate SaveBudgetInput
}

func (f *fakeRepo) DealExistsForTenant(_ context.Context, _, _ string) (bool, error) {
	return f.dealExists, nil
}
func (f *fakeRepo) List(_ context.Context, _ string, _ ListQuery) ([]BudgetResponse, error) {
	if f.budget != nil {
		return []BudgetResponse{*f.budget}, nil
	}
	return []BudgetResponse{}, nil
}
func (f *fakeRepo) FindByID(_ context.Context, _, _ string) (*BudgetResponse, error) {
	return f.budget, nil
}
func (f *fakeRepo) Create(_ context.Context, _, _ string, input SaveBudgetInput) (*BudgetResponse, error) {
	f.lastCreate = input
	id := "33333333-3333-4333-8333-333333333333"
	if input.ID != nil {
		id = *input.ID
	}
	var leadID *string
	if input.DealID != nil {
		leadID = input.DealID
	} else if input.LeadRef != "" {
		leadID = &input.LeadRef
	}
	return &BudgetResponse{
		ID:                         id,
		LeadID:                     leadID,
		DealID:                     input.DealID,
		ClientName:                 input.ClientName,
		Title:                      input.Title,
		Version:                    input.Version,
		Status:                     input.Status,
		TaxScheme:                  input.TaxScheme,
		AdminPercentage:            input.AdminPercentage,
		ContingencyPercentage:      input.ContingencyPercentage,
		UtilityPercentage:          input.UtilityPercentage,
		VatPercentage:              input.VatPercentage,
		SellerCommissionPercentage: input.SellerCommissionPercentage,
		SellerName:                 input.SellerName,
		Chapters:                   input.Chapters,
		Signature:                  input.Signature,
		CreatedAt:                  time.Now().UTC(),
		UpdatedAt:                  time.Now().UTC(),
	}, nil
}
func (f *fakeRepo) Update(_ context.Context, id, _ string, input SaveBudgetInput) (*BudgetResponse, error) {
	f.lastUpdate = input
	if f.budget == nil {
		return nil, nil
	}
	return &BudgetResponse{
		ID:                         id,
		LeadID:                     f.budget.LeadID,
		DealID:                     input.DealID,
		ClientName:                 input.ClientName,
		Title:                      input.Title,
		Version:                    input.Version,
		Status:                     input.Status,
		TaxScheme:                  input.TaxScheme,
		AdminPercentage:            input.AdminPercentage,
		ContingencyPercentage:      input.ContingencyPercentage,
		UtilityPercentage:          input.UtilityPercentage,
		VatPercentage:              input.VatPercentage,
		SellerCommissionPercentage: input.SellerCommissionPercentage,
		SellerName:                 input.SellerName,
		Chapters:                   input.Chapters,
		Signature:                  input.Signature,
		CreatedAt:                  f.budget.CreatedAt,
		UpdatedAt:                  time.Now().UTC(),
	}, nil
}
func (f *fakeRepo) Delete(_ context.Context, _, _ string) (bool, error) {
	return f.deleted, nil
}
func (f *fakeRepo) EnsureProjectForApprovedBudget(_ context.Context, _ string, _ *BudgetResponse) error {
	return nil
}

func withCtx(req *http.Request, params map[string]string) *http.Request {
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = middleware.WithAuth(ctx, middleware.AuthContext{TenantID: "t1", UserID: "u1"})
	return req.WithContext(ctx)
}

func TestBudgetsHandler(t *testing.T) {
	budgetID := "33333333-3333-4333-8333-333333333333"
	dealID := "f7a8b9c0-1d2e-4f3a-8b4c-5d6e7f8a9b0c"

	t.Run("create validates fields and verifies tenant deal ownership", func(t *testing.T) {
		h := NewHandler(NewService(&fakeRepo{dealExists: false}))

		badReq := withCtx(httptest.NewRequest(http.MethodPost, "/budgets", bytes.NewBufferString(`{"title":"A","clientName":""}`)), nil)
		badRec := httptest.NewRecorder()
		h.create(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", badRec.Code)
		}

		badPctReq := withCtx(httptest.NewRequest(http.MethodPost, "/budgets", bytes.NewBufferString(`{"title":"Cocina Integral","clientName":"Mariana","adminPercentage":150}`)), nil)
		badPctRec := httptest.NewRecorder()
		h.create(badPctRec, badPctReq)
		if badPctRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for percentage > 100, got %d", badPctRec.Code)
		}

		missingDealReq := withCtx(httptest.NewRequest(http.MethodPost, "/budgets", bytes.NewBufferString(`{"leadId":"`+dealID+`","title":"Remodelación Cocina","clientName":"Mariana Silva"}`)), nil)
		missingDealRec := httptest.NewRecorder()
		h.create(missingDealRec, missingDealReq)
		if missingDealRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when deal belongs to other tenant, got %d", missingDealRec.Code)
		}

		repo := &fakeRepo{dealExists: true}
		hOk := NewHandler(NewService(repo))
		okReq := withCtx(httptest.NewRequest(http.MethodPost, "/budgets", bytes.NewBufferString(`{"id":"`+budgetID+`","leadId":"`+dealID+`","title":"Presupuesto Cocina - Mariana","clientName":"Mariana Silva","taxScheme":"aiu","chapters":[{"id":"ch_1","order_index":1,"name":"01. Preliminares","items":[]}]}`)), nil)
		okRec := httptest.NewRecorder()
		hOk.create(okRec, okReq)
		if okRec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", okRec.Code, okRec.Body.String())
		}
		var out BudgetResponse
		if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.ID != budgetID || out.DealID == nil || *out.DealID != dealID || out.Status != "draft" || out.TaxScheme != "aiu" {
			t.Fatalf("unexpected create response: %+v", out)
		}
	})

	t.Run("list, get, update, delete enforce 404 and return expected status", func(t *testing.T) {
		hMissing := NewHandler(NewService(&fakeRepo{budget: nil, deleted: false}))
		getRec := httptest.NewRecorder()
		hMissing.get(getRec, withCtx(httptest.NewRequest(http.MethodGet, "/budgets/"+budgetID, nil), map[string]string{"id": budgetID}))
		if getRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", getRec.Code)
		}

		repo := &fakeRepo{
			dealExists: true,
			deleted:    true,
			budget: &BudgetResponse{
				ID:        budgetID,
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			},
		}
		h := NewHandler(NewService(repo))

		listRec := httptest.NewRecorder()
		h.list(listRec, withCtx(httptest.NewRequest(http.MethodGet, "/budgets", nil), nil))
		if listRec.Code != http.StatusOK {
			t.Fatalf("expected 200 on list, got %d", listRec.Code)
		}

		updReq := withCtx(
			httptest.NewRequest(http.MethodPut, "/budgets/"+budgetID, bytes.NewBufferString(`{"leadId":"`+dealID+`","title":"Cocina v2","clientName":"Mariana Silva","version":2,"status":"approved","taxScheme":"iva","chapters":[],"signature":{"signer_name":"Mariana","terms_accepted":true}}`)),
			map[string]string{"id": budgetID},
		)
		updRec := httptest.NewRecorder()
		h.update(updRec, updReq)
		if updRec.Code != http.StatusOK {
			t.Fatalf("expected 200 on update, got %d: %s", updRec.Code, updRec.Body.String())
		}

		delRec := httptest.NewRecorder()
		h.delete(delRec, withCtx(httptest.NewRequest(http.MethodDelete, "/budgets/"+budgetID, nil), map[string]string{"id": budgetID}))
		if delRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 on delete, got %d", delRec.Code)
		}
	})
}
