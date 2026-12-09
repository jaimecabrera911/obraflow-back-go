package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

var defaultCurrencyRegex = regexp.MustCompile(`^[A-Z]{3}$`)

// Config holds validated runtime configuration loaded from environment variables.
type Config struct {
	NodeEnv         string
	Port            int
	DatabaseURL     string
	AppURL          string
	JWTSecret       string
	JWTAccessTTL    int
	MailTransport   string
	SMTPURL         string
	SMTPTLSInsecure bool
	MailFrom        string
	DefaultCurrency string
}

// Load reads .env if present and validates all required environment variables.
func Load() (Config, error) {
	if _, err := os.Stat(".env"); err == nil {
		_ = godotenv.Load(".env")
	}
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup validates configuration using a custom lookup function (useful in tests).
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, fallback string) string {
		if v, ok := lookup(key); ok && v != "" {
			return v
		}
		return fallback
	}

	var errs []string

	nodeEnv := get("NODE_ENV", "development")
	switch nodeEnv {
	case "development", "test", "production":
	default:
		errs = append(errs, fmt.Sprintf("NODE_ENV must be development, test, or production (got %q)", nodeEnv))
	}

	portStr := get("PORT", "3000")
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		errs = append(errs, fmt.Sprintf("PORT must be a positive integer (got %q)", portStr))
	}

	databaseURL := strings.TrimSpace(get("DATABASE_URL", ""))
	if databaseURL == "" {
		errs = append(errs, "DATABASE_URL is required")
	}

	appURL := strings.TrimSpace(get("APP_URL", ""))
	if appURL == "" {
		errs = append(errs, "APP_URL is required")
	} else if u, err := url.ParseRequestURI(appURL); err != nil || u.Scheme == "" || u.Host == "" {
		errs = append(errs, fmt.Sprintf("APP_URL must be a valid URL (got %q)", appURL))
	}
	appURL = strings.TrimRight(appURL, "/")

	jwtSecret := get("JWT_SECRET", "")
	if len(jwtSecret) < 32 {
		errs = append(errs, "JWT_SECRET must be at least 32 characters")
	}

	ttlStr := get("JWT_ACCESS_TTL", "900")
	ttl, err := strconv.Atoi(ttlStr)
	if err != nil || ttl <= 0 {
		errs = append(errs, fmt.Sprintf("JWT_ACCESS_TTL must be a positive integer (got %q)", ttlStr))
	}

	mailTransport := get("MAIL_TRANSPORT", "file")
	if mailTransport != "file" && mailTransport != "smtp" {
		errs = append(errs, fmt.Sprintf("MAIL_TRANSPORT must be file or smtp (got %q)", mailTransport))
	}

	smtpURL := strings.TrimSpace(get("SMTP_URL", ""))
	if mailTransport == "smtp" && smtpURL == "" {
		errs = append(errs, "SMTP_URL is required when MAIL_TRANSPORT=smtp")
	}

	smtpTLSInsecure := strings.EqualFold(get("SMTP_TLS_INSECURE", "false"), "true")
	mailFrom := get("MAIL_FROM", "ObraFlow <no-reply@obraflow.local>")

	defaultCurrency := strings.ToUpper(strings.TrimSpace(get("DEFAULT_CURRENCY", "COP")))
	if !defaultCurrencyRegex.MatchString(defaultCurrency) {
		errs = append(errs, fmt.Sprintf("DEFAULT_CURRENCY must be a 3-letter ISO code (got %q)", defaultCurrency))
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid environment:\n%s", strings.Join(errs, "\n"))
	}

	return Config{
		NodeEnv:         nodeEnv,
		Port:            port,
		DatabaseURL:     databaseURL,
		AppURL:          appURL,
		JWTSecret:       jwtSecret,
		JWTAccessTTL:    ttl,
		MailTransport:   mailTransport,
		SMTPURL:         smtpURL,
		SMTPTLSInsecure: smtpTLSInsecure,
		MailFrom:        mailFrom,
		DefaultCurrency: defaultCurrency,
	}, nil
}
