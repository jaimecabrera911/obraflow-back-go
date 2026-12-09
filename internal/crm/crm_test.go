package crm

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
)

type fakeQuotesRepo struct {
	quote *QuoteResponse
}

func (f *fakeQuotesRepo) DealExistsForTenant(_ context.Context, _, _ string) (bool, error) {
	return true, nil
}
func (f *fakeQuotesRepo) ListQuotesByDeal(_ context.Context, _, _ string) ([]QuoteResponse, error) {
	return nil, nil
}
func (f *fakeQuotesRepo) FindQuoteByID(_ context.Context, _, _ string) (*QuoteResponse, error) {
	return f.quote, nil
}
func (f *fakeQuotesRepo) CreateQuote(_ context.Context, _, _ string, _ QuoteHeader, _ []PricedQuoteItem) (string, error) {
	return "q1", nil
}
func (f *fakeQuotesRepo) UpdateDraftQuote(_ context.Context, _, _ string, _ QuoteHeader, _ []PricedQuoteItem) (bool, error) {
	return true, nil
}
func (f *fakeQuotesRepo) ChangeStatus(_ context.Context, _, _, _, _ string) (bool, error) {
	return true, nil
}

type fakeActivitiesRepo struct {
	activity *ActivityResponse
}

func (f *fakeActivitiesRepo) FindClientForTenant(_ context.Context, _, _ string) (bool, error) {
	return true, nil
}
func (f *fakeActivitiesRepo) FindDealForTenant(_ context.Context, _, _ string) (*DealClientRef, error) {
	return &DealClientRef{ID: "d1", ClientID: "c1"}, nil
}
func (f *fakeActivitiesRepo) ListActivities(_ context.Context, _ string, _ ListActivitiesQuery) (*ListActivitiesResponse, error) {
	return nil, nil
}
func (f *fakeActivitiesRepo) FindActivityByID(_ context.Context, _, _ string) (*ActivityResponse, error) {
	return f.activity, nil
}
func (f *fakeActivitiesRepo) CreateActivity(_ context.Context, _, _ string, input CreateActivityInput) (*ActivityResponse, error) {
	return &ActivityResponse{ID: "a1", ClientID: input.ClientID, DealID: input.DealID, Type: input.Type, Title: input.Title}, nil
}
func (f *fakeActivitiesRepo) CompleteActivity(_ context.Context, id, _ string, notes *string) (*ActivityResponse, error) {
	return &ActivityResponse{ID: id, ResultNotes: notes}, nil
}
func (f *fakeActivitiesRepo) DeleteActivity(_ context.Context, _, _ string) (bool, error) {
	return true, nil
}

func TestQuotePricingAndTransitions(t *testing.T) {
	items := PriceItems([]QuoteItemInput{
		{Category: "01", Description: "Cerramiento", Unit: "ml", Quantity: 12000, UnitPrice: 3500},
		{Category: "02", Description: "Excavación", Unit: "m3", Quantity: 45000, UnitPrice: 1800},
	})
	if items[0].TotalPrice != 420000 || items[1].TotalPrice != 810000 {
		t.Fatalf("unexpected line totals: %+v", items)
	}
	header := BuildQuoteHeader("COT-1", "USD", 1900, nil, nil, items)
	if header.Subtotal != 1230000 || header.TaxAmount != 233700 || header.Total != 1463700 {
		t.Fatalf("unexpected header totals: %+v", header)
	}

	var apiErr *httpx.ApiError
	svc := NewQuotesService(&fakeQuotesRepo{quote: &QuoteResponse{ID: "q1", Status: "sent"}}, "")
	_, err := svc.UpdateQuote(context.Background(), "t1", "q1", UpdateQuoteInput{})
	if !errors.As(err, &apiErr) || apiErr.Code != "QUOTE_NOT_EDITABLE" {
		t.Fatalf("expected QUOTE_NOT_EDITABLE, got %v", err)
	}

	svcDraft := NewQuotesService(&fakeQuotesRepo{quote: &QuoteResponse{ID: "q1", Status: "draft"}}, "")
	_, err = svcDraft.ChangeStatus(context.Background(), "t1", "q1", "approved")
	if !errors.As(err, &apiErr) || apiErr.Code != "QUOTE_INVALID_STATUS_TRANSITION" {
		t.Fatalf("expected QUOTE_INVALID_STATUS_TRANSITION, got %v", err)
	}
}

func TestActivityValidationHandler(t *testing.T) {
	h := NewActivitiesHandler(NewActivitiesService(&fakeActivitiesRepo{}))
	ctx := middleware.WithAuth(context.Background(), middleware.AuthContext{TenantID: "t1", UserID: "u1"})

	// Missing scheduledAt for site_visit -> 400
	req := httptest.NewRequest(http.MethodPost, "/crm/activities", bytes.NewBufferString(`{"clientId":"a1d2c3b4-5e6f-4a7b-8c9d-0e1f2a3b4c5d","type":"site_visit","title":"Visita"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.createActivity(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when scheduledAt missing for site_visit, got %d", rec.Code)
	}

	// Missing both clientId and dealId -> 400
	req2 := httptest.NewRequest(http.MethodPost, "/crm/activities", bytes.NewBufferString(`{"type":"note","title":"Nota sin vinculo"}`)).WithContext(ctx)
	rec2 := httptest.NewRecorder()
	h.createActivity(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when missing clientId and dealId, got %d", rec2.Code)
	}

	// Valid note with clientId -> 201
	req3 := httptest.NewRequest(http.MethodPost, "/crm/activities", bytes.NewBufferString(`{"clientId":"a1d2c3b4-5e6f-4a7b-8c9d-0e1f2a3b4c5d","type":"note","title":"Nota interna"}`)).WithContext(ctx)
	rec3 := httptest.NewRecorder()
	h.createActivity(rec3, req3)
	if rec3.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid note, got %d: %s", rec3.Code, rec3.Body.String())
	}
}
