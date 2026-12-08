package catalog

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
	items   []CatalogItemResponse
	deleted bool
}

func (f *fakeRepo) List(_ context.Context, _ string, _ ListQuery) ([]CatalogItemResponse, error) {
	if f.items == nil {
		return []CatalogItemResponse{}, nil
	}
	return f.items, nil
}
func (f *fakeRepo) Create(_ context.Context, _, _ string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	id := "44444444-4444-4444-8444-444444444444"
	if input.ID != nil {
		id = *input.ID
	}
	out := CatalogItemResponse{
		ID:                id,
		Code:              input.Code,
		Name:              input.Name,
		Category:          input.Category,
		Unit:              input.Unit,
		UnitCost:          input.UnitCost,
		SuggestedSupplier: input.SuggestedSupplier,
		Notes:             input.Notes,
		CreatedAt:         time.Now().UTC(),
		UpdatedAt:         time.Now().UTC(),
	}
	f.items = append(f.items, out)
	return &out, nil
}
func (f *fakeRepo) Update(_ context.Context, id, _ string, input SaveCatalogItemInput) (*CatalogItemResponse, error) {
	for i := range f.items {
		if f.items[i].ID == id {
			f.items[i].Code = input.Code
			f.items[i].Name = input.Name
			f.items[i].Category = input.Category
			f.items[i].Unit = input.Unit
			f.items[i].UnitCost = input.UnitCost
			f.items[i].SuggestedSupplier = input.SuggestedSupplier
			f.items[i].Notes = input.Notes
			f.items[i].UpdatedAt = time.Now().UTC()
			return &f.items[i], nil
		}
	}
	return nil, nil
}
func (f *fakeRepo) Delete(_ context.Context, _, _ string) (bool, error) {
	return f.deleted, nil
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

func TestCatalogHandler(t *testing.T) {
	itemID := "44444444-4444-4444-8444-444444444444"

	t.Run("create validates fields and returns 201", func(t *testing.T) {
		h := NewHandler(NewService(&fakeRepo{}))

		badRec := httptest.NewRecorder()
		h.create(badRec, withCtx(httptest.NewRequest(http.MethodPost, "/catalog", bytes.NewBufferString(`{"name":"A","category":"invalid","unit":"","unitCost":-5}`)), nil))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", badRec.Code)
		}

		okRec := httptest.NewRecorder()
		h.create(okRec, withCtx(httptest.NewRequest(http.MethodPost, "/catalog", bytes.NewBufferString(`{"id":"`+itemID+`","code":"M-01","name":"Cemento Gris","category":"material","unit":"un","unitCost":3450000}`)), nil))
		if okRec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", okRec.Code, okRec.Body.String())
		}
		var out CatalogItemResponse
		if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.ID != itemID || out.UnitCost != 3450000 || out.Category != "material" {
			t.Fatalf("unexpected response: %+v", out)
		}
	})

	t.Run("seed, list, update, delete enforce 404 and idempotency", func(t *testing.T) {
		repo := &fakeRepo{deleted: true}
		h := NewHandler(NewService(repo))

		seedRec := httptest.NewRecorder()
		h.seed(seedRec, withCtx(httptest.NewRequest(http.MethodPost, "/catalog/seed", nil), nil))
		if seedRec.Code != http.StatusCreated || len(repo.items) != len(defaultSeedItems) {
			t.Fatalf("expected 201 with %d seeded items, got code=%d len=%d", len(defaultSeedItems), seedRec.Code, len(repo.items))
		}

		// Calling seed twice does not duplicate codes
		seedRec2 := httptest.NewRecorder()
		h.seed(seedRec2, withCtx(httptest.NewRequest(http.MethodPost, "/catalog/seed", nil), nil))
		if len(repo.items) != len(defaultSeedItems) {
			t.Fatalf("expected idempotent seed count %d, got %d", len(defaultSeedItems), len(repo.items))
		}

		// Update existing -> 200; missing -> 404
		updOk := httptest.NewRecorder()
		h.update(updOk, withCtx(httptest.NewRequest(http.MethodPut, "/catalog/"+itemID, bytes.NewBufferString(`{"name":"Arena","category":"material","unit":"kg","unitCost":5000000}`)), map[string]string{"id": itemID}))
		if updOk.Code != http.StatusOK {
			t.Fatalf("expected 200 on update, got %d: %s", updOk.Code, updOk.Body.String())
		}

		missingID := "55555555-5555-4555-8555-555555555555"
		updMissing := httptest.NewRecorder()
		h.update(updMissing, withCtx(httptest.NewRequest(http.MethodPut, "/catalog/"+missingID, bytes.NewBufferString(`{"name":"Arena","category":"material","unit":"kg","unitCost":5000000}`)), map[string]string{"id": missingID}))
		if updMissing.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on missing update, got %d", updMissing.Code)
		}

		// Delete -> 204
		delRec := httptest.NewRecorder()
		h.delete(delRec, withCtx(httptest.NewRequest(http.MethodDelete, "/catalog/"+itemID, nil), map[string]string{"id": itemID}))
		if delRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 on delete, got %d", delRec.Code)
		}
	})
}
