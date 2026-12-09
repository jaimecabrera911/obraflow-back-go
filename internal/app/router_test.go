package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"obraflow-back/internal/config"
)

func TestRouterPublicAndDocsEndpoints(t *testing.T) {
	router := NewRouter(Dependencies{
		Config: config.Config{
			NodeEnv:         "test",
			Port:            3000,
			DatabaseURL:     "postgres://localhost:5432/test",
			AppURL:          "http://localhost:3000",
			JWTSecret:       "12345678901234567890123456789012",
			JWTAccessTTL:    900,
			DefaultCurrency: "COP",
		},
	})

	// Root hello
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "Hello World!" {
		t.Fatalf("expected 200 Hello World!, got %d %q", rec.Code, rec.Body.String())
	}

	// OpenAPI JSON
	recSpec := httptest.NewRecorder()
	router.ServeHTTP(recSpec, httptest.NewRequest(http.MethodGet, "/api/v1/docs-json", nil))
	if recSpec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /docs-json, got %d", recSpec.Code)
	}
	var spec map[string]any
	if err := json.Unmarshal(recSpec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	if spec["openapi"] != "3.0.3" {
		t.Fatalf("unexpected openapi version: %v", spec["openapi"])
	}
	paths := spec["paths"].(map[string]any)
	loginOp := paths["/auth/login"].(map[string]any)["post"].(map[string]any)
	if loginOp["requestBody"] == nil {
		t.Fatal("expected /auth/login OpenAPI spec to include requestBody with example")
	}
	login200 := loginOp["responses"].(map[string]any)["200"].(map[string]any)
	if login200["content"] == nil {
		t.Fatal("expected /auth/login 200 response to include example content")
	}

	// Protected route without auth returns 401 TOKEN_INVALID
	recAuth := httptest.NewRecorder()
	router.ServeHTTP(recAuth, httptest.NewRequest(http.MethodGet, "/api/v1/branches", nil))
	if recAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/v1/branches without auth, got %d", recAuth.Code)
	}
}
