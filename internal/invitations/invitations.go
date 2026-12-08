package invitations

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/auth"
	"obraflow-back/internal/crypto"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/middleware"
	"obraflow-back/internal/ratelimit"
)

const (
	invitationTTL = 7 * 24 * time.Hour
	refreshTTL    = 30 * 24 * time.Hour
)

type InvitationResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	RoleID    string    `json:"roleId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type RoleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type InviterRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type PendingInvitationItem struct {
	ID        string     `json:"id"`
	Email     string     `json:"email"`
	Role      RoleRef    `json:"role"`
	InvitedBy InviterRef `json:"invitedBy"`
	ExpiresAt time.Time  `json:"expiresAt"`
	CreatedAt time.Time  `json:"createdAt"`
}

type AcceptResult struct {
	Status  string
	Session *auth.SessionResponse
	Tenant  *AcceptedTenant
}

type AcceptedTenant struct {
	TenantID   string `json:"tenantId"`
	TenantName string `json:"tenantName"`
}

type AcceptRepoResult struct {
	Branch       string // "created" or "existing"
	UserID       string
	TenantID     string
	TenantName   string
	RoleID       string
	RoleName     string
	Permissions  []string
	FamilyID     string
	RefreshToken string
}

type Repository interface {
	FindRoleInTenant(ctx context.Context, roleID, tenantID string) (*RoleRef, error)
	FindTenant(ctx context.Context, tenantID string) (name string, found bool, err error)
	IsMemberOfTenant(ctx context.Context, email, tenantID string) (bool, error)
	HasActivePendingInvitation(ctx context.Context, email, tenantID string) (bool, error)
	CreateInvitation(ctx context.Context, tenantID, email, roleID, tokenHash, invitedByUserID string, expiresAt time.Time) (*InvitationResponse, error)
	ListPendingInvitations(ctx context.Context, tenantID string) ([]PendingInvitationItem, error)
	DeleteInvitation(ctx context.Context, id, tenantID string) (bool, error)
	AcceptInvitation(ctx context.Context, tokenHash string, name, password *string) (*AcceptRepoResult, error)
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) FindRoleInTenant(ctx context.Context, roleID, tenantID string) (*RoleRef, error) {
	var ref RoleRef
	err := r.pool.QueryRow(ctx, `SELECT id, name FROM roles WHERE id = $1 AND tenant_id = $2`, roleID, tenantID).
		Scan(&ref.ID, &ref.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

func (r *PGRepository) FindTenant(ctx context.Context, tenantID string) (string, bool, error) {
	var name string
	err := r.pool.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1`, tenantID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return name, true, nil
}

func (r *PGRepository) IsMemberOfTenant(ctx context.Context, email, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM memberships m
			INNER JOIN users u ON u.id = m.user_id
			WHERE m.tenant_id = $1 AND u.email = $2
		)
	`, tenantID, email).Scan(&exists)
	return exists, err
}

func (r *PGRepository) HasActivePendingInvitation(ctx context.Context, email, tenantID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM invitations
			WHERE tenant_id = $1 AND email = $2 AND accepted_at IS NULL AND expires_at > $3
		)
	`, tenantID, email, time.Now().UTC()).Scan(&exists)
	return exists, err
}

func (r *PGRepository) CreateInvitation(ctx context.Context, tenantID, email, roleID, tokenHash, invitedByUserID string, expiresAt time.Time) (*InvitationResponse, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		DELETE FROM invitations
		WHERE tenant_id = $1 AND email = $2 AND accepted_at IS NULL AND expires_at <= $3
	`, tenantID, email, now); err != nil {
		return nil, err
	}

	var res InvitationResponse
	err = tx.QueryRow(ctx, `
		INSERT INTO invitations (tenant_id, email, role_id, token_hash, invited_by_user_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, email, role_id, expires_at
	`, tenantID, email, roleID, tokenHash, invitedByUserID, expiresAt).
		Scan(&res.ID, &res.Email, &res.RoleID, &res.ExpiresAt)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return nil, httpx.NewError(http.StatusConflict, "INVITATION_PENDING", "Ya existe una invitación pendiente para este email")
		}
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	res.ExpiresAt = res.ExpiresAt.UTC()
	return &res, nil
}

func (r *PGRepository) ListPendingInvitations(ctx context.Context, tenantID string) ([]PendingInvitationItem, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT i.id, i.email, ro.id, ro.name, u.id, u.name, u.email, i.expires_at, i.created_at
		FROM invitations i
		INNER JOIN roles ro ON ro.id = i.role_id
		INNER JOIN users u ON u.id = i.invited_by_user_id
		WHERE i.tenant_id = $1 AND i.accepted_at IS NULL AND i.expires_at > $2
		ORDER BY i.created_at DESC
	`, tenantID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]PendingInvitationItem, 0)
	for rows.Next() {
		var item PendingInvitationItem
		if err := rows.Scan(
			&item.ID, &item.Email,
			&item.Role.ID, &item.Role.Name,
			&item.InvitedBy.ID, &item.InvitedBy.Name, &item.InvitedBy.Email,
			&item.ExpiresAt, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		item.ExpiresAt = item.ExpiresAt.UTC()
		item.CreatedAt = item.CreatedAt.UTC()
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *PGRepository) DeleteInvitation(ctx context.Context, id, tenantID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM invitations WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (r *PGRepository) AcceptInvitation(ctx context.Context, tokenHash string, name, password *string) (*AcceptRepoResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var invID, tenantID, email, roleID string
	var expiresAt time.Time
	var acceptedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, tenant_id, email, role_id, expires_at, accepted_at
		FROM invitations WHERE token_hash = $1 FOR UPDATE
	`, tokenHash).Scan(&invID, &tenantID, &email, &roleID, &expiresAt, &acceptedAt)
	if errors.Is(err, pgx.ErrNoRows) || acceptedAt != nil {
		return nil, httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if !expiresAt.After(now) {
		return nil, httpx.NewError(http.StatusBadRequest, "TOKEN_EXPIRED", "El enlace ha caducado; solicita una nueva invitación")
	}

	var tenantName, tenantStatus string
	var suspendedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT name, status, suspended_at FROM tenants WHERE id = $1
	`, tenantID).Scan(&tenantName, &tenantStatus, &suspendedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return nil, err
	}
	if tenantStatus != "active" || suspendedAt != nil {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	var roleName string
	err = tx.QueryRow(ctx, `SELECT name FROM roles WHERE id = $1 AND tenant_id = $2`, roleID, tenantID).Scan(&roleName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return nil, err
	}

	var existingUserID string
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1 FOR UPDATE`, email).Scan(&existingUserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	if errors.Is(err, pgx.ErrNoRows) {
		if name == nil || strings.TrimSpace(*name) == "" || password == nil || *password == "" {
			return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "El nombre y la contraseña son requeridos para crear tu cuenta")
		}
		passwordHash, err := crypto.HashPassword(*password)
		if err != nil {
			return nil, err
		}

		var newUserID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO users (name, email, password_hash, email_verified_at, last_tenant_id)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, strings.TrimSpace(*name), email, passwordHash, now, tenantID).Scan(&newUserID); err != nil {
			return nil, err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO memberships (tenant_id, user_id, role_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (tenant_id, user_id) DO NOTHING
		`, tenantID, newUserID, roleID); err != nil {
			return nil, err
		}

		if _, err := tx.Exec(ctx, `UPDATE invitations SET accepted_at = $1 WHERE id = $2`, now, invID); err != nil {
			return nil, err
		}

		familyID := uuid.NewString()
		refreshToken, refreshTokenHash, err := crypto.CreateOpaqueToken()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO refresh_tokens (user_id, tenant_id, family_id, token_hash, expires_at)
			VALUES ($1, $2, $3, $4, $5)
		`, newUserID, tenantID, familyID, refreshTokenHash, now.Add(refreshTTL)); err != nil {
			return nil, err
		}

		permRows, err := tx.Query(ctx, `SELECT permission_key FROM role_permissions WHERE role_id = $1`, roleID)
		if err != nil {
			return nil, err
		}
		perms := make([]string, 0)
		for permRows.Next() {
			var p string
			if err := permRows.Scan(&p); err != nil {
				permRows.Close()
				return nil, err
			}
			perms = append(perms, p)
		}
		permRows.Close()
		if err := permRows.Err(); err != nil {
			return nil, err
		}

		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}

		return &AcceptRepoResult{
			Branch:       "created",
			UserID:       newUserID,
			TenantID:     tenantID,
			TenantName:   tenantName,
			RoleID:       roleID,
			RoleName:     roleName,
			Permissions:  perms,
			FamilyID:     familyID,
			RefreshToken: refreshToken,
		}, nil
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO memberships (tenant_id, user_id, role_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, user_id) DO NOTHING
	`, tenantID, existingUserID, roleID); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE invitations SET accepted_at = $1 WHERE id = $2`, now, invID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &AcceptRepoResult{
		Branch:     "existing",
		TenantID:   tenantID,
		TenantName: tenantName,
	}, nil
}

type Service struct {
	repo         Repository
	mailer       mail.Mailer
	jwt          *crypto.JWTManager
	appURL       string
	jwtAccessTTL int
	logger       *slog.Logger
}

func NewService(repo Repository, mailer mail.Mailer, jwt *crypto.JWTManager, appURL string, jwtAccessTTL int, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		repo:         repo,
		mailer:       mailer,
		jwt:          jwt,
		appURL:       appURL,
		jwtAccessTTL: jwtAccessTTL,
		logger:       logger,
	}
}

func (s *Service) CreateInvitation(ctx context.Context, authCtx middleware.AuthContext, email, roleID string) (*InvitationResponse, error) {
	role, err := s.repo.FindRoleInTenant(ctx, roleID, authCtx.TenantID)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, httpx.NewError(http.StatusNotFound, "NOT_FOUND", "El rol no existe en el tenant activo")
	}
	if strings.EqualFold(role.Name, "owner") {
		return nil, httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "No se puede invitar con el rol owner")
	}

	isMember, err := s.repo.IsMemberOfTenant(ctx, email, authCtx.TenantID)
	if err != nil {
		return nil, err
	}
	if isMember {
		return nil, httpx.NewError(http.StatusConflict, "ALREADY_MEMBER", "El usuario ya es miembro de este tenant")
	}

	hasPending, err := s.repo.HasActivePendingInvitation(ctx, email, authCtx.TenantID)
	if err != nil {
		return nil, err
	}
	if hasPending {
		return nil, httpx.NewError(http.StatusConflict, "INVITATION_PENDING", "Ya existe una invitación pendiente para este email")
	}

	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().UTC().Add(invitationTTL)

	created, err := s.repo.CreateInvitation(ctx, authCtx.TenantID, email, roleID, tokenHash, authCtx.UserID, expiresAt)
	if err != nil {
		return nil, err
	}

	tenantName, found, err := s.repo.FindTenant(ctx, authCtx.TenantID)
	if err != nil || !found {
		tenantName = "la empresa"
	}

	url := s.appURL + "/invitaciones/" + token
	if err := s.mailer.Send(ctx, mail.Message{
		ToEmail:  email,
		Subject:  "Invitación a unirte a " + tenantName + " en ObraFlow",
		Template: "invitation",
		Data: struct {
			TenantName string
			RoleName   string
			URL        string
		}{TenantName: tenantName, RoleName: role.Name, URL: url},
	}); err != nil {
		s.logger.Error("No se pudo enviar correo de invitación", "email", email, "error", err)
	}

	return created, nil
}

func (s *Service) ListInvitations(ctx context.Context, tenantID string) ([]PendingInvitationItem, error) {
	return s.repo.ListPendingInvitations(ctx, tenantID)
}

func (s *Service) CancelInvitation(ctx context.Context, tenantID, id string) error {
	deleted, err := s.repo.DeleteInvitation(ctx, id, tenantID)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Invitación no encontrada")
	}
	return nil
}

func (s *Service) AcceptInvitation(ctx context.Context, token string, name, password *string) (*AcceptResult, error) {
	res, err := s.repo.AcceptInvitation(ctx, crypto.SHA256(token), name, password)
	if err != nil {
		return nil, err
	}

	if res.Branch == "created" {
		accessToken, err := s.jwt.Sign(res.UserID, res.TenantID, res.FamilyID)
		if err != nil {
			return nil, err
		}
		return &AcceptResult{
			Status: "created",
			Session: &auth.SessionResponse{
				AccessToken:  accessToken,
				RefreshToken: res.RefreshToken,
				ExpiresIn:    s.jwtAccessTTL,
				ActiveTenant: auth.ActiveTenantSession{
					ID:          res.TenantID,
					Name:        res.TenantName,
					Role:        res.RoleName,
					Permissions: res.Permissions,
				},
				Memberships: []auth.SessionMembership{
					{
						TenantID:   res.TenantID,
						TenantName: res.TenantName,
						RoleID:     res.RoleID,
						RoleName:   res.RoleName,
					},
				},
			},
		}, nil
	}

	return &AcceptResult{
		Status: "existing",
		Tenant: &AcceptedTenant{
			TenantID:   res.TenantID,
			TenantName: res.TenantName,
		},
	}, nil
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) RegisterRoutes(r chi.Router, sec *middleware.Security, limiter *ratelimit.Limiter) {
	r.With(
		limiter.Middleware("tenant-invitations", 20, time.Hour, ratelimit.TenantOrIPKey),
		sec.RequirePermissions("members.invite"),
	).Post("/members/invitations", h.createInvitation)
	r.With(sec.RequirePermissions("members.view")).Get("/members/invitations", h.listInvitations)
	r.With(sec.RequirePermissions("members.invite")).Delete("/members/invitations/{id}", h.cancelInvitation)

	r.Post("/invitations/accept", h.acceptInvitation)
}

func (h *Handler) createInvitation(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	var body struct {
		Email  string `json:"email"`
		RoleID string `json:"roleId"`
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
	roleID, err := httpx.ParseUUID(body.RoleID, "El ID del rol debe ser un UUID válido")
	if err != nil {
		issues = append(issues, httpx.ValidationIssue{Path: "roleId", Message: "El ID del rol debe ser un UUID válido"})
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.CreateInvitation(r.Context(), authCtx, email, roleID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (h *Handler) listInvitations(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	list, err := h.service.ListInvitations(r.Context(), authCtx.TenantID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
}

func (h *Handler) cancelInvitation(w http.ResponseWriter, r *http.Request) {
	authCtx, _ := middleware.AuthFromContext(r.Context())
	id, err := httpx.ParseUUID(chi.URLParam(r, "id"), "El ID de la invitación debe ser un UUID válido")
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.CancelInvitation(r.Context(), authCtx.TenantID, id); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteNoContent(w)
}

func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token    string  `json:"token"`
		Name     *string `json:"name"`
		Password *string `json:"password"`
	}
	if err := httpx.DecodeJSON(r, &body, false); err != nil {
		httpx.WriteError(w, err)
		return
	}

	var issues []httpx.ValidationIssue
	if body.Token == "" || len(body.Token) > 200 {
		issues = append(issues, httpx.ValidationIssue{Path: "token", Message: "El token es obligatorio"})
	}
	if body.Name != nil {
		trimmed := strings.TrimSpace(*body.Name)
		n := utf8.RuneCountInString(trimmed)
		if n < 2 || n > 120 {
			issues = append(issues, httpx.ValidationIssue{Path: "name", Message: "El nombre debe tener al menos 2 caracteres"})
		} else {
			body.Name = &trimmed
		}
	}
	if body.Password != nil {
		if issue := auth.ValidatePassword("password", *body.Password); issue != nil {
			issues = append(issues, *issue)
		}
	}
	if len(issues) > 0 {
		httpx.WriteError(w, httpx.ValidationError("Datos inválidos", issues...))
		return
	}

	res, err := h.service.AcceptInvitation(r.Context(), body.Token, body.Name, body.Password)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	if res.Status == "created" {
		httpx.WriteJSON(w, http.StatusCreated, res.Session)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res.Tenant)
}
