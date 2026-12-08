package ratelimit

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiterAndExtractors(t *testing.T) {
	l := NewLimiter()
	for i := 0; i < 3; i++ {
		if !l.Allow("k1", 3, time.Minute) {
			t.Fatalf("expected attempt %d to pass", i+1)
		}
	}
	if l.Allow("k1", 3, time.Minute) {
		t.Fatal("expected 4th attempt to be rate limited")
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"  Ana@Acme.com "}`))
	req.RemoteAddr = "127.0.0.1:12345"
	if got := EmailOrIPKey(req); got != "ana@acme.com" {
		t.Fatalf("expected ana@acme.com, got %q", got)
	}
	bodyAfter, _ := io.ReadAll(req.Body)
	if string(bodyAfter) == "" {
		t.Fatal("expected request body to remain readable after EmailOrIPKey")
	}

	// JWT tenant extraction
	// {"tid":"tenant-123"} -> eyJ0aWQiOiJ0ZW5hbnQtMTIzIn0
	invReq := httptest.NewRequest(http.MethodPost, "/api/v1/members/invitations", nil)
	invReq.Header.Set("Authorization", "Bearer hdr.eyJ0aWQiOiJ0ZW5hbnQtMTIzIn0.sig")
	if got := TenantOrIPKey(invReq); got != "tenant:tenant-123" {
		t.Fatalf("expected tenant:tenant-123, got %q", got)
	}
}
