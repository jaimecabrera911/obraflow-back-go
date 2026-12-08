package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOptionalJSONAndValidators(t *testing.T) {
	var payload struct {
		A Optional[string] `json:"a"`
		B Optional[string] `json:"b"`
		C Optional[string] `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":null,"b":"val"}`), &payload); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if !payload.A.Set || payload.A.Value != nil {
		t.Fatalf("expected A set=true value=nil, got %+v", payload.A)
	}
	if !payload.B.Set || payload.B.Value == nil || *payload.B.Value != "val" {
		t.Fatalf("expected B set=true value=val, got %+v", payload.B)
	}
	if payload.C.Set {
		t.Fatalf("expected C set=false, got %+v", payload.C)
	}

	if email, ok := ValidateEmail("  ANA@Acme.COM "); !ok || email != "ana@acme.com" {
		t.Fatalf("expected normalized email, got %q ok=%v", email, ok)
	}
	if _, ok := ValidateEmail("not-an-email"); ok {
		t.Fatal("expected invalid email")
	}

	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"name":"Ana","extra":1}`))
	var strictDst struct {
		Name string `json:"name"`
	}
	if err := DecodeJSON(req, &strictDst, true); err == nil {
		t.Fatal("expected strict decode to reject unknown field")
	}
}
