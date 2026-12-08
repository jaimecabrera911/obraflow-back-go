package auth

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"obraflow-back/internal/httpx"
	"obraflow-back/internal/middleware"
	"obraflow-back/internal/ratelimit"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// RegisterRoutes mounts all /auth endpoints onto r with matching rate limits and guards.
func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security, limiter *ratelimit.Limiter) {
	r.Route("/auth", func(r chi.Router) {
		r.With(limiter.Middleware("register-ip", 5, time.Hour, ratelimit.ClientIP)).
			Post("/register", h.register)

		r.Post("/verify-email", h.verifyEmail)
		r.Post("/resend-verification", h.resendVerification)

		r.With(
			limiter.Middleware("login-ip", 10, time.Minute, ratelimit.ClientIP),
			limiter.Middleware("login-email", 5, time.Minute, ratelimit.EmailOrIPKey),
		).Post("/login", h.login)

		r.Post("/refresh", h.refresh)
		r.Post("/logout", h.logout)

		r.With(sec.RequirePermissions()).Post("/switch-tenant", h.switchTenant)
		r.With(sec.RequirePermissions()).Get("/me", h.me)
		r.With(sec.RequirePermissions()).Patch("/me", h.updateProfile)
		r.With(sec.RequirePermissions()).Post("/me/password", h.changePassword)

		r.With(
			limiter.Middleware("forgot-ip", 10, 15*time.Minute, ratelimit.ClientIP),
			limiter.Middleware("forgot-email", 3, 15*time.Minute, ratelimit.EmailOrIPKey),
		).Post("/forgot-password", h.forgotPassword)

		r.Post("/reset-password", h.resetPassword)
	})
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string `json:"name"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		TenantName string `json:"tenantName"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	name := strings.TrimSpace(body.Name)
	if utf8.RuneCountInString(name) < 2 || utf8.RuneCountInString(name) > 120 {
		issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"})
	}
	email, ok := httpx.ValidateEmail(body.Email)
	if !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "email", Message: "Email inválido"})
	}
	if issue := ValidatePassword("password", body.Password); issue != nil {
		issues = append(issues, *issue)
	}
	tenantName := strings.TrimSpace(body.TenantName)
	if utf8.RuneCountInString(tenantName) < 2 || utf8.RuneCountInString(tenantName) > 120 {
		issues = append(issues, httpx.ValidationIssue{Path: "tenantName", Message: "El nombre del tenant debe tener al menos 2 caracteres"})
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.Register(r.Context(), name, email, body.Password, tenantName)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.Token == "" || len(body.Token) > 200 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "token", Message: "El token es obligatorio"}))
		return
	}

	res, err := h.service.VerifyEmail(r.Context(), body.Token)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) resendVerification(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	email, ok := httpx.ValidateEmail(body.Email)
	if !ok {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "email", Message: "Email inválido"}))
		return
	}

	res, err := h.service.ResendVerification(r.Context(), email)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, res)
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	email, ok := httpx.ValidateEmail(body.Email)
	if !ok {
		issues = append(issues, httpx.ValidationIssue{Path: "email", Message: "Email inválido"})
	}
	if body.Password == "" || utf8.RuneCountInString(body.Password) > 128 {
		issues = append(issues, httpx.ValidationIssue{Path: "password", Message: "La contraseña es obligatoria"})
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.Login(r.Context(), email, body.Password)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.RefreshToken == "" || len(body.RefreshToken) > 200 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "refreshToken", Message: "El refresh token es obligatorio"}))
		return
	}

	res, err := h.service.Refresh(r.Context(), body.RefreshToken)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if body.RefreshToken == "" || len(body.RefreshToken) > 200 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "refreshToken", Message: "El refresh token es obligatorio"}))
		return
	}

	if err := h.service.Logout(r.Context(), body.RefreshToken); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}

func (h *Handler) switchTenant(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := middleware.AuthFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "Falta el access token"))
		return
	}
	var body struct {
		TenantID string `json:"tenantId"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	tenantID, err := httpx.ParseUUID(body.TenantID, "ID de tenant inválido")
	if err != nil {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "tenantId", Message: "ID de tenant inválido"}))
		return
	}

	res, err := h.service.SwitchTenant(r.Context(), authCtx, tenantID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := middleware.AuthFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "Falta el access token"))
		return
	}
	res, err := h.service.Me(r.Context(), authCtx)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := middleware.AuthFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "Falta el access token"))
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := httpx.DecodeJSON(r, &body, true); err != nil {
		httpx.WriteError(w, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	n := utf8.RuneCountInString(name)
	if n < 2 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"}))
		return
	}
	if n > 120 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "name", Message: "El nombre no puede superar 120 caracteres"}))
		return
	}

	res, err := h.service.UpdateProfile(r.Context(), authCtx.UserID, name)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	authCtx, ok := middleware.AuthFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "Falta el access token"))
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	if body.CurrentPassword == "" || utf8.RuneCountInString(body.CurrentPassword) > 128 {
		issues = append(issues, httpx.ValidationIssue{Path: "currentPassword", Message: "La contraseña actual es obligatoria"})
	}
	if issue := ValidatePassword("newPassword", body.NewPassword); issue != nil {
		issues = append(issues, *issue)
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	if err := h.service.ChangePassword(r.Context(), authCtx, body.CurrentPassword, body.NewPassword); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}

func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	email, ok := httpx.ValidateEmail(body.Email)
	if !ok {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", httpx.ValidationIssue{Path: "email", Message: "Email inválido"}))
		return
	}

	res, err := h.service.ForgotPassword(r.Context(), email)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, res)
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var issues []httpx.ValidationIssue
	if body.Token == "" || len(body.Token) > 200 {
		issues = append(issues, httpx.ValidationIssue{Path: "token", Message: "El token es obligatorio"})
	}
	if issue := ValidatePassword("password", body.Password); issue != nil {
		issues = append(issues, *issue)
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.ResetPassword(r.Context(), body.Token, body.Password)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
