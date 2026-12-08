package crm

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"obraflow-back/internal/middleware"
)

type fakeSurveysRepo struct {
	dealExists bool
	survey     *TechnicalSurveyResponse
	photoFile  *SurveyPhotoFile
	deleted    bool
	lastUpsert UpsertSurveyInput
	lastUpload UploadSurveyPhotoInput
}

func (f *fakeSurveysRepo) DealExistsForTenant(_ context.Context, _, _ string) (bool, error) {
	return f.dealExists, nil
}

func (f *fakeSurveysRepo) GetSurvey(_ context.Context, dealID, _ string) (*TechnicalSurveyResponse, error) {
	if !f.dealExists {
		return nil, nil
	}
	if f.survey != nil {
		return f.survey, nil
	}
	return &TechnicalSurveyResponse{DealID: dealID, Photos: make([]SurveyPhotoResponse, 0)}, nil
}

func (f *fakeSurveysRepo) UpsertSurvey(_ context.Context, dealID, _, _ string, input UpsertSurveyInput) (*TechnicalSurveyResponse, error) {
	if !f.dealExists {
		return nil, nil
	}
	f.lastUpsert = input
	now := time.Now().UTC()
	return &TechnicalSurveyResponse{
		DealID:    dealID,
		VisitDate: input.VisitDate.Value,
		Notes:     input.Notes.Value,
		Photos:    make([]SurveyPhotoResponse, 0),
		UpdatedAt: &now,
	}, nil
}

func (f *fakeSurveysRepo) CreatePhoto(_ context.Context, dealID, _, _ string, input UploadSurveyPhotoInput) (*SurveyPhotoResponse, error) {
	f.lastUpload = input
	return &SurveyPhotoResponse{
		ID:          "8f1e2d3c-4b5a-6978-9012-abcdef123456",
		DealID:      dealID,
		Area:        input.Area,
		Caption:     input.Caption,
		ContentType: input.ContentType,
		FileSize:    len(input.Data),
		CreatedAt:   time.Now().UTC(),
	}, nil
}

func (f *fakeSurveysRepo) FindPhotoFile(_ context.Context, _, _, _ string) (*SurveyPhotoFile, error) {
	return f.photoFile, nil
}

func (f *fakeSurveysRepo) DeletePhoto(_ context.Context, _, _, _ string) (bool, error) {
	return f.deleted, nil
}

func withChiParams(req *http.Request, params map[string]string) *http.Request {
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = middleware.WithAuth(ctx, middleware.AuthContext{TenantID: "t1", UserID: "u1"})
	return req.WithContext(ctx)
}

func TestSurveyHandlers(t *testing.T) {
	dealID := "f7a8b9c0-1d2e-4f3a-8b4c-5d6e7f8a9b0c"
	photoID := "8f1e2d3c-4b5a-6978-9012-abcdef123456"

	t.Run("getSurvey returns 404 when deal missing", func(t *testing.T) {
		h := NewSurveysHandler(NewSurveysService(&fakeSurveysRepo{dealExists: false}))
		req := withChiParams(httptest.NewRequest(http.MethodGet, "/crm/deals/"+dealID+"/survey", nil), map[string]string{"dealId": dealID})
		rec := httptest.NewRecorder()
		h.getSurvey(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
	})

	t.Run("upsertSurvey validates date and saves survey", func(t *testing.T) {
		repo := &fakeSurveysRepo{dealExists: true}
		h := NewSurveysHandler(NewSurveysService(repo))

		badReq := withChiParams(
			httptest.NewRequest(http.MethodPut, "/crm/deals/"+dealID+"/survey", bytes.NewBufferString(`{"visitDate":"25-11-2026"}`)),
			map[string]string{"dealId": dealID},
		)
		badRec := httptest.NewRecorder()
		h.upsertSurvey(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid date, got %d", badRec.Code)
		}

		okReq := withChiParams(
			httptest.NewRequest(http.MethodPut, "/crm/deals/"+dealID+"/survey", bytes.NewBufferString(`{"visitDate":"2026-11-25","notes":"<p>Notas</p>","moveToSiteVisit":true}`)),
			map[string]string{"dealId": dealID},
		)
		okRec := httptest.NewRecorder()
		h.upsertSurvey(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", okRec.Code, okRec.Body.String())
		}
		var out TechnicalSurveyResponse
		if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if out.VisitDate == nil || *out.VisitDate != "2026-11-25" || !repo.lastUpsert.MoveToSiteVisit {
			t.Fatalf("unexpected survey result: %+v", out)
		}
	})

	t.Run("uploadPhoto validates mime type and area", func(t *testing.T) {
		repo := &fakeSurveysRepo{dealExists: true}
		h := NewSurveysHandler(NewSurveysService(repo))

		buildMultipart := func(area, caption string, payload []byte) *http.Request {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("area", area)
			if caption != "" {
				_ = mw.WriteField("caption", caption)
			}
			fw, _ := mw.CreateFormFile("file", "photo.jpg")
			_, _ = fw.Write(payload)
			_ = mw.Close()
			req := httptest.NewRequest(http.MethodPost, "/crm/deals/"+dealID+"/survey/photos", &buf)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			return withChiParams(req, map[string]string{"dealId": dealID})
		}

		// Plain text is rejected by content sniffing
		txtRec := httptest.NewRecorder()
		h.uploadPhoto(txtRec, buildMultipart("Cocina", "Prueba", []byte("not-an-image")))
		if txtRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for non-image file, got %d", txtRec.Code)
		}

		// Invalid area is rejected
		jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
		areaRec := httptest.NewRecorder()
		h.uploadPhoto(areaRec, buildMultipart("Terraza", "Prueba", jpegBytes))
		if areaRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid area, got %d", areaRec.Code)
		}

		// Valid JPEG upload succeeds
		okRec := httptest.NewRecorder()
		h.uploadPhoto(okRec, buildMultipart("Cocina", "Estado actual - Cocina", jpegBytes))
		if okRec.Code != http.StatusCreated {
			t.Fatalf("expected 201 for valid jpeg upload, got %d: %s", okRec.Code, okRec.Body.String())
		}
		if repo.lastUpload.ContentType != "image/jpeg" || repo.lastUpload.Area != "Cocina" {
			t.Fatalf("unexpected uploaded metadata: %+v", repo.lastUpload)
		}
	})

	t.Run("getPhotoFile and deletePhoto", func(t *testing.T) {
		repo := &fakeSurveysRepo{
			dealExists: true,
			photoFile:  &SurveyPhotoFile{ContentType: "image/jpeg", Data: []byte{0xFF, 0xD8, 0xFF, 0xE0}},
			deleted:    true,
		}
		h := NewSurveysHandler(NewSurveysService(repo))

		getReq := withChiParams(httptest.NewRequest(http.MethodGet, "/crm/deals/"+dealID+"/survey/photos/"+photoID+"/file", nil), map[string]string{"dealId": dealID, "photoId": photoID})
		getRec := httptest.NewRecorder()
		h.getPhotoFile(getRec, getReq)
		if getRec.Code != http.StatusOK || getRec.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("expected 200 image/jpeg, got %d (%s)", getRec.Code, getRec.Header().Get("Content-Type"))
		}

		delReq := withChiParams(httptest.NewRequest(http.MethodDelete, "/crm/deals/"+dealID+"/survey/photos/"+photoID, nil), map[string]string{"dealId": dealID, "photoId": photoID})
		delRec := httptest.NewRecorder()
		h.deletePhoto(delRec, delReq)
		if delRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", delRec.Code)
		}
	})
}
