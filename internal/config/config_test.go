package config

import "testing"

func TestLoadFromLookup(t *testing.T) {
	validEnv := map[string]string{
		"DATABASE_URL": "postgres://user:pass@localhost:5432/obraflow",
		"APP_URL":      "http://localhost:3000/",
		"JWT_SECRET":   "12345678901234567890123456789012",
	}
	lookup := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	cfg, err := LoadFromLookup(lookup(validEnv))
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}
	if cfg.Port != 3000 || cfg.JWTAccessTTL != 900 || cfg.MailTransport != "file" || cfg.AppURL != "http://localhost:3000" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.DefaultCurrency != "COP" {
		t.Fatalf("expected default currency COP, got %q", cfg.DefaultCurrency)
	}

	// Short JWT secret
	bad := map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost:5432/db",
		"APP_URL":      "http://localhost:3000",
		"JWT_SECRET":   "short",
	}
	if _, err := LoadFromLookup(lookup(bad)); err == nil {
		t.Fatal("expected error for short JWT_SECRET")
	}

	// SMTP without SMTP_URL
	badSMTP := map[string]string{
		"DATABASE_URL":   "postgres://u:p@localhost:5432/db",
		"APP_URL":        "http://localhost:3000",
		"JWT_SECRET":     "12345678901234567890123456789012",
		"MAIL_TRANSPORT": "smtp",
	}
	if _, err := LoadFromLookup(lookup(badSMTP)); err == nil {
		t.Fatal("expected error when MAIL_TRANSPORT=smtp without SMTP_URL")
	}

	// Invalid DEFAULT_CURRENCY
	badCurrency := map[string]string{
		"DATABASE_URL":     "postgres://u:p@localhost:5432/db",
		"APP_URL":          "http://localhost:3000",
		"JWT_SECRET":       "12345678901234567890123456789012",
		"DEFAULT_CURRENCY": "COPES",
	}
	if _, err := LoadFromLookup(lookup(badCurrency)); err == nil {
		t.Fatal("expected error for invalid DEFAULT_CURRENCY")
	}
}
