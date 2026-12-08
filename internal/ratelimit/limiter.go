package ratelimit

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"obraflow-back/internal/httpx"
)

type bucket struct {
	count   int
	resetAt time.Time
}

// Limiter is an in-memory fixed-window rate limiter safe for concurrent requests.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
}

// NewLimiter constructs a new Limiter.
func NewLimiter() *Limiter {
	return &Limiter{
		buckets: make(map[string]*bucket),
		now:     time.Now,
	}
}

// Allow checks and increments the counter for key within window.
func (l *Limiter) Allow(key string, limit int, window time.Duration) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok || !now.Before(b.resetAt) {
		l.buckets[key] = &bucket{
			count:   1,
			resetAt: now.Add(window),
		}
		return true
	}
	if b.count >= limit {
		return false
	}
	b.count++
	return true
}

// Middleware enforces a fixed-window rate limit using keyFn and returns 429 RATE_LIMITED on excess.
func (l *Limiter) Middleware(name string, limit int, window time.Duration, keyFn func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := name + ":" + keyFn(r)
			if !l.Allow(key, limit, window) {
				httpx.WriteError(w, httpx.NewError(http.StatusTooManyRequests, "RATE_LIMITED", "Too Many Requests"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientIP extracts the remote IP address without port.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

// EmailOrIPKey reads the JSON body's email field (preserving r.Body for the handler) or falls back to ClientIP.
func EmailOrIPKey(r *http.Request) string {
	if r.Body == nil {
		return ClientIP(r)
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return ClientIP(r)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	var payload struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		if email := strings.ToLower(strings.TrimSpace(payload.Email)); email != "" {
			return email
		}
	}
	return ClientIP(r)
}

// TenantOrIPKey extracts tid from the Authorization Bearer JWT payload (without signature check, matching NestJS throttler) or falls back to ClientIP.
func TenantOrIPKey(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		parts := strings.Split(strings.TrimPrefix(authHeader, "Bearer "), ".")
		if len(parts) == 3 {
			if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
				var claims struct {
					TenantID string `json:"tid"`
				}
				if json.Unmarshal(raw, &claims) == nil && claims.TenantID != "" {
					return "tenant:" + claims.TenantID
				}
			}
		}
	}
	return ClientIP(r)
}
