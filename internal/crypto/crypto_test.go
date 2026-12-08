package crypto

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestArgon2HashAndVerify(t *testing.T) {
	hash, err := HashPassword("obraflow-2026-segura")
	if err != nil {
		t.Fatalf("hash failed: %v", err)
	}
	ok, err := VerifyPassword(hash, "obraflow-2026-segura")
	if err != nil || !ok {
		t.Fatalf("expected password to verify, ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong-password-here")
	if err != nil || ok {
		t.Fatalf("expected wrong password to fail, ok=%v err=%v", ok, err)
	}
}

func TestOpaqueToken(t *testing.T) {
	t1, h1, err := CreateOpaqueToken()
	if err != nil {
		t.Fatalf("CreateOpaqueToken failed: %v", err)
	}
	t2, h2, err := CreateOpaqueToken()
	if err != nil {
		t.Fatalf("CreateOpaqueToken failed: %v", err)
	}
	if t1 == t2 || h1 == h2 {
		t.Fatal("tokens must be unique")
	}
	if SHA256(t1) != h1 {
		t.Fatal("SHA256 mismatch")
	}
}

func TestJWTManager(t *testing.T) {
	mgr := NewJWTManager("12345678901234567890123456789012", 900)
	tok, err := mgr.Sign("u1", "t1", "s1")
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	claims, err := mgr.Verify(tok)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if claims.Subject != "u1" || claims.TenantID != "t1" || claims.SessionID != "s1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if _, err := mgr.Verify("bad.token.value"); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("expected ErrTokenInvalid, got %v", err)
	}

	expiredTok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, AccessClaims{
		TenantID:  "t1",
		SessionID: "s1",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "u1",
			Issuer:    "obraflow",
			Audience:  jwt.ClaimStrings{"obraflow"},
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
		},
	}).SignedString([]byte("12345678901234567890123456789012"))
	if err != nil {
		t.Fatalf("sign expired token failed: %v", err)
	}
	if _, err := mgr.Verify(expiredTok); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got %v", err)
	}
}
