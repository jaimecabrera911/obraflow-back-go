package dailylogs

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"obraflow-back/internal/httpx"
)

type fakeDailyLogRepo struct {
	projectExists bool
	logExists     bool
	updated       *DailyLogResponse
	photos        []PhotoResponse
}

func (f *fakeDailyLogRepo) ProjectExists(_ context.Context, _, _ string) (bool, error) {
	return f.projectExists, nil
}
func (f *fakeDailyLogRepo) LogExists(_ context.Context, _, _, _ string) (bool, error) {
	return f.logExists, nil
}
func (f *fakeDailyLogRepo) List(_ context.Context, _, _ string) ([]DailyLogResponse, error) {
	return f.photosLogs(), nil
}
func (f *fakeDailyLogRepo) ListPublic(_ context.Context, _ string) ([]DailyLogResponse, error) {
	return f.photosLogs(), nil
}
func (f *fakeDailyLogRepo) photosLogs() []DailyLogResponse {
	return []DailyLogResponse{{
		ID:              "log-1",
		ProjectID:       "p1",
		Date:            "2026-12-09",
		Weather:         "sunny",
		OfficialsCount:  2,
		HelpersCount:    3,
		TotalWorkers:    5,
		Notes:           "Avance de mampostería",
		VisibleToClient: true,
		Photos:          f.photos,
		CreatedAt:       time.Now().UTC(),
	}}
}
func (f *fakeDailyLogRepo) Create(_ context.Context, _, projectID, _ string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	return &DailyLogResponse{
		ID:              "log-new",
		ProjectID:       projectID,
		Date:            input.Date,
		Weather:         input.Weather,
		OfficialsCount:  input.OfficialsCount,
		HelpersCount:    input.HelpersCount,
		TotalWorkers:    input.OfficialsCount + input.HelpersCount,
		DowntimeHours:   input.DowntimeHours,
		DowntimeReason:  input.DowntimeReason,
		Notes:           input.Notes,
		VisibleToClient: input.VisibleToClient != nil && *input.VisibleToClient,
		AuthorName:      input.AuthorName,
		AuthorRole:      input.AuthorRole,
		Photos:          []PhotoResponse{},
		CreatedAt:       time.Now().UTC(),
	}, nil
}
func (f *fakeDailyLogRepo) Update(_ context.Context, _, projectID, logID string, input SaveDailyLogInput) (*DailyLogResponse, error) {
	if f.updated == nil {
		return nil, nil
	}
	return &DailyLogResponse{
		ID:              logID,
		ProjectID:       projectID,
		Date:            input.Date,
		Weather:         input.Weather,
		OfficialsCount:  input.OfficialsCount,
		HelpersCount:    input.HelpersCount,
		Notes:           input.Notes,
		VisibleToClient: input.VisibleToClient != nil && *input.VisibleToClient,
		Photos:          []PhotoResponse{},
		CreatedAt:       time.Now().UTC(),
	}, nil
}
func (f *fakeDailyLogRepo) Delete(_ context.Context, _, _, _ string) (bool, error) {
	return f.logExists, nil
}
func (f *fakeDailyLogRepo) CreatePhoto(_ context.Context, _, projectID, logID, caption, contentType string, data []byte) (*PhotoResponse, error) {
	return &PhotoResponse{
		ID:        "photo-1",
		LogID:     logID,
		URL:       "/crm/projects/" + projectID + "/daily-logs/" + logID + "/photos/photo-1/file",
		Caption:   caption,
		CreatedAt: time.Now().UTC(),
	}, nil
}
func (f *fakeDailyLogRepo) FindPhotoFile(_ context.Context, _, _, _, _ string) (*PhotoFile, error) {
	return &PhotoFile{ContentType: "image/jpeg", Data: []byte("bytes")}, nil
}
func (f *fakeDailyLogRepo) FindPublicPhotoFile(_ context.Context, _, _, _ string) (*PhotoFile, error) {
	return &PhotoFile{ContentType: "image/jpeg", Data: []byte("bytes")}, nil
}

func TestDailyLogService(t *testing.T) {
	var apiErr *httpx.ApiError

	t.Run("lists logs for existing project", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true})
		logs, err := svc.List(context.Background(), "t1", "p1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(logs) != 1 || logs[0].TotalWorkers != 5 {
			t.Fatalf("unexpected logs: %+v", logs)
		}
	})

	t.Run("returns not found when project missing on list", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: false})
		_, err := svc.List(context.Background(), "t1", "p1")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			t.Fatalf("expected 404, got %v", err)
		}
	})

	t.Run("creates log with defaults applied", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true})
		res, err := svc.Create(context.Background(), "t1", "p1", "u1", SaveDailyLogInput{
			Weather:        "sunny",
			OfficialsCount: 2,
			HelpersCount:   1,
			DowntimeHours:  3,
			Notes:          "  Jornada normal  ",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Notes != "Jornada normal" || res.TotalWorkers != 3 {
			t.Fatalf("unexpected log: %+v", res)
		}
		if res.DowntimeHours != 0 {
			t.Fatalf("downtime should reset on non-rainy weather, got %v", res.DowntimeHours)
		}
	})

	t.Run("rejects empty notes", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true})
		_, err := svc.Create(context.Background(), "t1", "p1", "u1", SaveDailyLogInput{Weather: "sunny"})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != "VALIDATION_ERROR" {
			t.Fatalf("expected 400 VALIDATION_ERROR, got %v", err)
		}
	})

	t.Run("rejects invalid weather", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true})
		_, err := svc.Create(context.Background(), "t1", "p1", "u1", SaveDailyLogInput{Weather: "snowy", Notes: "x"})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
			t.Fatalf("expected 400, got %v", err)
		}
	})

	t.Run("returns not found when updating missing log", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true})
		_, err := svc.Update(context.Background(), "t1", "p1", "log-x", SaveDailyLogInput{Weather: "rainy", Notes: "x"})
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			t.Fatalf("expected 404, got %v", err)
		}
	})

	t.Run("deletes existing log", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{logExists: true})
		if err := svc.Delete(context.Background(), "t1", "p1", "log-1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("returns not found when deleting missing log", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{logExists: false})
		err := svc.Delete(context.Background(), "t1", "p1", "log-x")
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			t.Fatalf("expected 404, got %v", err)
		}
	})

	t.Run("uploads photo to existing log", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{projectExists: true, logExists: true})
		photo, err := svc.UploadPhoto(context.Background(), "t1", "p1", "log-1", "image/jpeg", "  Fachada  ", []byte("bytes"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if photo.Caption != "Fachada" || photo.LogID != "log-1" {
			t.Fatalf("unexpected photo: %+v", photo)
		}
	})

	t.Run("rejects photo for missing log", func(t *testing.T) {
		svc := NewService(&fakeDailyLogRepo{logExists: false})
		_, err := svc.UploadPhoto(context.Background(), "t1", "p1", "log-x", "image/jpeg", "", []byte("bytes"))
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			t.Fatalf("expected 404, got %v", err)
		}
	})
}
