package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// ValidationIssue represents a single field validation failure.
type ValidationIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ApiError represents a domain or HTTP error with a stable machine-readable code.
type ApiError struct {
	Status  int    `json:"-"`
	Code    string `json:"error"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func (e *ApiError) Error() string {
	return e.Code + ": " + e.Message
}

// NewError creates a structured ApiError.
func NewError(status int, code, message string, details ...any) *ApiError {
	var d any
	if len(details) > 0 {
		d = details[0]
	}
	return &ApiError{
		Status:  status,
		Code:    code,
		Message: message,
		Details: d,
	}
}

// ValidationError builds a 400 VALIDATION_ERROR response with optional field issues.
func ValidationError(message string, issues ...ValidationIssue) *ApiError {
	if message == "" {
		message = "Datos inválidos"
	}
	if len(issues) > 0 {
		return NewError(http.StatusBadRequest, "VALIDATION_ERROR", message, issues)
	}
	return NewError(http.StatusBadRequest, "VALIDATION_ERROR", message)
}

type errorEnvelope struct {
	StatusCode int    `json:"statusCode"`
	Code       string `json:"error"`
	Message    string `json:"message"`
	Details    any    `json:"details,omitempty"`
}

// WriteJSON serializes payload with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// WriteNoContent writes HTTP 204 without a body.
func WriteNoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// WriteError writes an ApiError or falls back to 500 INTERNAL_ERROR.
func WriteError(w http.ResponseWriter, err error) {
	var apiErr *ApiError
	if errors.As(err, &apiErr) {
		WriteJSON(w, apiErr.Status, errorEnvelope{
			StatusCode: apiErr.Status,
			Code:       apiErr.Code,
			Message:    apiErr.Message,
			Details:    apiErr.Details,
		})
		return
	}
	WriteJSON(w, http.StatusInternalServerError, errorEnvelope{
		StatusCode: http.StatusInternalServerError,
		Code:       "INTERNAL_ERROR",
		Message:    "Error interno",
	})
}

// DecodeJSON decodes a JSON request body into dst, returning a 400 VALIDATION_ERROR on failure.
func DecodeJSON(r *http.Request, dst any, strict bool) error {
	if r.Body == nil {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "Cuerpo vacío"})
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "No se pudo leer el cuerpo"})
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "Cuerpo JSON requerido"})
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "JSON inválido"})
	}
	if dec.More() {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "JSON inválido"})
	}
	return nil
}

// DecodeOptionalJSON decodes a JSON body when non-empty, or leaves dst as zero value if empty.
func DecodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "No se pudo leer el cuerpo"})
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(dst); err != nil {
		return ValidationError("Datos inválidos", ValidationIssue{Path: "", Message: "JSON inválido"})
	}
	return nil
}

// Optional distinguishes an omitted JSON field (Set=false) from an explicit null (Set=true, Value=nil).
type Optional[T any] struct {
	Set   bool
	Value *T
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// PaginationMeta matches the API pagination contract.
type PaginationMeta struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	Total      int `json:"total"`
	TotalPages int `json:"totalPages"`
}

// NewPaginationMeta computes totalPages from total and limit.
func NewPaginationMeta(page, limit, total int) PaginationMeta {
	totalPages := 0
	if total > 0 && limit > 0 {
		totalPages = int(math.Ceil(float64(total) / float64(limit)))
	}
	return PaginationMeta{
		Page:       page,
		Limit:      limit,
		Total:      total,
		TotalPages: totalPages,
	}
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// EscapeLike escapes SQL LIKE wildcards.
func EscapeLike(text string) string {
	return likeEscaper.Replace(text)
}

// IsUniqueViolation reports whether err is a PostgreSQL 23505 unique violation.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ParseUUID validates a UUID path/query/body parameter.
func ParseUUID(raw, message string) (string, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", ValidationError("Datos inválidos", ValidationIssue{Path: "id", Message: message})
	}
	return id.String(), nil
}

// ValidateEmail normalizes (trim + lowercase) and validates an email address.
func ValidateEmail(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || len(trimmed) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Address != trimmed || !strings.Contains(trimmed, ".") {
		return "", false
	}
	parts := strings.Split(trimmed, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.HasPrefix(parts[1], ".") || strings.HasSuffix(parts[1], ".") {
		return "", false
	}
	return trimmed, true
}

// UTC normalizes a time value to UTC for consistent ISO 8601 JSON serialization.
func UTC(t time.Time) time.Time {
	return t.UTC()
}

// UTCPtr normalizes an optional time pointer to UTC.
func UTCPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
