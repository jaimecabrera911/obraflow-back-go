package designs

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

type fakeRepo struct {
	dealExists   bool
	designExists bool
	project      *DesignProjectResponse
	deleted      bool
	photoFile    *DesignPhotoFile
	photoDeleted bool
	lastCreate   SaveDesignInput
	lastUpdate   SaveDesignInput
}

func (f *fakeRepo) DealExistsForTenant(_ context.Context, _, _ string) (bool, error) {
	return f.dealExists, nil
}
func (f *fakeRepo) DesignExistsForTenant(_ context.Context, _, _ string) (bool, error) {
	return f.designExists, nil
}
func (f *fakeRepo) List(_ context.Context, _ string, _ ListQuery) ([]DesignProjectResponse, error) {
	if f.project == nil {
		return []DesignProjectResponse{}, nil
	}
	return []DesignProjectResponse{*f.project}, nil
}
func (f *fakeRepo) FindByID(_ context.Context, _, _ string) (*DesignProjectResponse, error) {
	return f.project, nil
}
func (f *fakeRepo) Create(_ context.Context, _, _ string, input SaveDesignInput) (*DesignProjectResponse, error) {
	f.lastCreate = input
	id := "11111111-1111-4111-8111-111111111111"
	if input.ID != nil {
		id = *input.ID
	}
	return &DesignProjectResponse{
		ID:              id,
		LeadID:          input.LeadRef,
		DealID:          input.DealID,
		ProjectName:     input.ProjectName,
		ClientName:      input.ClientName,
		ClientPhone:     input.ClientPhone,
		ClientAddress:   input.ClientAddress,
		ActiveVersionID: input.ActiveVersionID,
		Versions:        input.Versions,
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}, nil
}
func (f *fakeRepo) Update(_ context.Context, id, _ string, input SaveDesignInput) (*DesignProjectResponse, error) {
	f.lastUpdate = input
	if f.project == nil {
		return nil, nil
	}
	return &DesignProjectResponse{
		ID:              id,
		LeadID:          input.LeadRef,
		DealID:          input.DealID,
		ProjectName:     input.ProjectName,
		ClientName:      input.ClientName,
		ClientPhone:     input.ClientPhone,
		ClientAddress:   input.ClientAddress,
		ActiveVersionID: input.ActiveVersionID,
		Versions:        input.Versions,
		CreatedAt:       f.project.CreatedAt,
		UpdatedAt:       time.Now().UTC(),
	}, nil
}
func (f *fakeRepo) Delete(_ context.Context, _, _ string) (bool, error) {
	return f.deleted, nil
}
func (f *fakeRepo) CreatePhoto(_ context.Context, designID, _, _, contentType string, data []byte) (*DesignPhotoResponse, error) {
	photoID := "22222222-2222-4222-8222-222222222222"
	return &DesignPhotoResponse{
		ID:          photoID,
		DesignID:    designID,
		URL:         "/designs/" + designID + "/photos/" + photoID + "/file",
		ContentType: contentType,
		FileSize:    len(data),
		CreatedAt:   time.Now().UTC(),
	}, nil
}
func (f *fakeRepo) FindPhotoFile(_ context.Context, _, _, _ string) (*DesignPhotoFile, error) {
	return f.photoFile, nil
}
func (f *fakeRepo) DeletePhoto(_ context.Context, _, _, _ string) (bool, error) {
	return f.photoDeleted, nil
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

func TestDesignsHandler(t *testing.T) {
	designID := "11111111-1111-4111-8111-111111111111"
	dealID := "f7a8b9c0-1d2e-4f3a-8b4c-5d6e7f8a9b0c"

	t.Run("create validates fields and verifies tenant deal", func(t *testing.T) {
		h := NewHandler(NewService(&fakeRepo{dealExists: false}))

		badReq := withCtx(httptest.NewRequest(http.MethodPost, "/designs", bytes.NewBufferString(`{"projectName":"A","clientName":""}`)), nil)
		badRec := httptest.NewRecorder()
		h.create(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", badRec.Code)
		}

		missingDealReq := withCtx(httptest.NewRequest(http.MethodPost, "/designs", bytes.NewBufferString(`{"leadId":"`+dealID+`","projectName":"Cocina Integral","clientName":"Mariana Silva"}`)), nil)
		missingDealRec := httptest.NewRecorder()
		h.create(missingDealRec, missingDealReq)
		if missingDealRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when deal belongs to other tenant, got %d", missingDealRec.Code)
		}

		repo := &fakeRepo{dealExists: true}
		hOk := NewHandler(NewService(repo))
		okReq := withCtx(httptest.NewRequest(http.MethodPost, "/designs", bytes.NewBufferString(`{"id":"`+designID+`","leadId":"`+dealID+`","projectName":"Diseño Cocina - Mariana","clientName":"Mariana Silva"}`)), nil)
		okRec := httptest.NewRecorder()
		hOk.create(okRec, okReq)
		if okRec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", okRec.Code, okRec.Body.String())
		}
		var out DesignProjectResponse
		if err := json.Unmarshal(okRec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.ID != designID || out.DealID == nil || *out.DealID != dealID || out.ActiveVersionID == "" {
			t.Fatalf("unexpected create response: %+v", out)
		}
	})

	t.Run("get, update, delete enforce 404 and return expected status", func(t *testing.T) {
		hMissing := NewHandler(NewService(&fakeRepo{project: nil, deleted: false}))
		getRec := httptest.NewRecorder()
		hMissing.get(getRec, withCtx(httptest.NewRequest(http.MethodGet, "/designs/"+designID, nil), map[string]string{"id": designID}))
		if getRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", getRec.Code)
		}

		repo := &fakeRepo{
			dealExists: true,
			deleted:    true,
			project: &DesignProjectResponse{
				ID:        designID,
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			},
		}
		h := NewHandler(NewService(repo))
		updReq := withCtx(
			httptest.NewRequest(http.MethodPut, "/designs/"+designID, bytes.NewBufferString(`{"leadId":"`+dealID+`","projectName":"Cocina v2","clientName":"Mariana","activeVersionId":"ver_1","versions":[{"id":"ver_1","versionNumber":1}]}`)),
			map[string]string{"id": designID},
		)
		updRec := httptest.NewRecorder()
		h.update(updRec, updReq)
		if updRec.Code != http.StatusOK {
			t.Fatalf("expected 200 on update, got %d: %s", updRec.Code, updRec.Body.String())
		}

		delRec := httptest.NewRecorder()
		h.delete(delRec, withCtx(httptest.NewRequest(http.MethodDelete, "/designs/"+designID, nil), map[string]string{"id": designID}))
		if delRec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 on delete, got %d", delRec.Code)
		}
	})

	t.Run("upload, download, delete design photos validate MIME, tenant ownership, and 404", func(t *testing.T) {
		photoID := "22222222-2222-4222-8222-222222222222"
		jpegData := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}

		newUploadReq := func(payload []byte) *http.Request {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			fw, err := mw.CreateFormFile("file", "photo.jpg")
			if err != nil {
				t.Fatalf("CreateFormFile: %v", err)
			}
			if _, err := fw.Write(payload); err != nil {
				t.Fatalf("Write: %v", err)
			}
			_ = mw.Close()
			req := httptest.NewRequest(http.MethodPost, "/designs/"+designID+"/photos", &buf)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			return withCtx(req, map[string]string{"id": designID})
		}

		// Design missing / cross-tenant -> 404
		hMissing := NewHandler(NewService(&fakeRepo{designExists: false}))
		rec404 := httptest.NewRecorder()
		hMissing.uploadPhoto(rec404, newUploadReq(jpegData))
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when design missing, got %d: %s", rec404.Code, rec404.Body.String())
		}

		// Non-image content -> 400
		hOk := NewHandler(NewService(&fakeRepo{
			designExists: true,
			photoFile:    &DesignPhotoFile{ContentType: "image/jpeg", Data: jpegData},
			photoDeleted: true,
		}))
		recBad := httptest.NewRecorder()
		hOk.uploadPhoto(recBad, newUploadReq([]byte("<html>not an image</html>")))
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for non-image MIME, got %d: %s", recBad.Code, recBad.Body.String())
		}

		// Valid JPEG upload -> 201 + URL
		recCreated := httptest.NewRecorder()
		hOk.uploadPhoto(recCreated, newUploadReq(jpegData))
		if recCreated.Code != http.StatusCreated {
			t.Fatalf("expected 201 for valid jpeg upload, got %d: %s", recCreated.Code, recCreated.Body.String())
		}
		var out DesignPhotoResponse
		if err := json.Unmarshal(recCreated.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal upload response: %v", err)
		}
		if out.URL != "/designs/"+designID+"/photos/"+photoID+"/file" || out.ContentType != "image/jpeg" || out.FileSize != len(jpegData) {
			t.Fatalf("unexpected upload response: %+v", out)
		}

		// Get binary file -> 200 + Content-Type
		recFile := httptest.NewRecorder()
		hOk.getPhotoFile(recFile, withCtx(httptest.NewRequest(http.MethodGet, "/designs/"+designID+"/photos/"+photoID+"/file", nil), map[string]string{"id": designID, "photoId": photoID}))
		if recFile.Code != http.StatusOK || recFile.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(recFile.Body.Bytes(), jpegData) {
			t.Fatalf("unexpected getPhotoFile result: code=%d ct=%s len=%d", recFile.Code, recFile.Header().Get("Content-Type"), recFile.Body.Len())
		}

		// Delete photo -> 204
		recDel := httptest.NewRecorder()
		hOk.deletePhoto(recDel, withCtx(httptest.NewRequest(http.MethodDelete, "/designs/"+designID+"/photos/"+photoID, nil), map[string]string{"id": designID, "photoId": photoID}))
		if recDel.Code != http.StatusNoContent {
			t.Fatalf("expected 204 on photo delete, got %d", recDel.Code)
		}

		// Delete missing photo -> 404
		recDelMissing := httptest.NewRecorder()
		hMissing.deletePhoto(recDelMissing, withCtx(httptest.NewRequest(http.MethodDelete, "/designs/"+designID+"/photos/"+photoID, nil), map[string]string{"id": designID, "photoId": photoID}))
		if recDelMissing.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on missing photo delete, got %d", recDelMissing.Code)
		}
	})
}
