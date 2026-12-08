package auth

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/google/uuid"

	"obraflow-back/internal/crypto"
	"obraflow-back/internal/httpx"
	"obraflow-back/internal/mail"
	"obraflow-back/internal/middleware"
)

const (
	verificationTTL  = 24 * time.Hour
	refreshTTL       = 30 * 24 * time.Hour
	passwordResetTTL = time.Hour

	ResendVerificationMessage = "Si la cuenta existe y no está verificada, enviamos un correo."
	ForgotPasswordMessage     = "Si la cuenta existe, enviamos un correo con instrucciones."
)

type ActiveTenantSession struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
}

type SessionMembership struct {
	TenantID   string `json:"tenantId"`
	TenantName string `json:"tenantName"`
	RoleID     string `json:"roleId"`
	RoleName   string `json:"roleName"`
}

type SessionResponse struct {
	AccessToken  string              `json:"accessToken"`
	RefreshToken string              `json:"refreshToken"`
	ExpiresIn    int                 `json:"expiresIn"`
	ActiveTenant ActiveTenantSession `json:"activeTenant"`
	Memberships  []SessionMembership `json:"memberships"`
}

type RoleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProfileActiveTenant struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Role        RoleRef  `json:"role"`
	Permissions []string `json:"permissions"`
}

type ProfileMembership struct {
	TenantID   string `json:"tenantId"`
	TenantName string `json:"tenantName"`
	RoleName   string `json:"roleName"`
}

type ProfileResponse struct {
	User         UserProfileRecord   `json:"user"`
	ActiveTenant ProfileActiveTenant `json:"activeTenant"`
	Memberships  []ProfileMembership `json:"memberships"`
}

// PickActiveTenant selects lastTenantId when it is still an active membership; otherwise the oldest membership.
func PickActiveTenant(lastTenantID *string, memberships []MembershipInfo) (MembershipInfo, bool) {
	if lastTenantID != nil {
		for _, m := range memberships {
			if m.TenantID == *lastTenantID && m.TenantStatus == "active" {
				return m, true
			}
		}
	}
	if len(memberships) > 0 {
		return memberships[0], true
	}
	return MembershipInfo{}, false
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

func (s *Service) Register(ctx context.Context, name, email, password, tenantName string) (map[string]string, error) {
	passwordHash, err := crypto.HashPassword(password)
	if err != nil {
		return nil, err
	}
	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}

	userID, tenantID, err := s.repo.Register(ctx, RegisterRecord{
		Name:           name,
		Email:          email,
		PasswordHash:   passwordHash,
		TenantName:     tenantName,
		TokenHash:      tokenHash,
		TokenExpiresAt: time.Now().UTC().Add(verificationTTL),
	})
	if err != nil {
		return nil, err
	}

	s.sendVerificationEmail(ctx, MailRecipient{Name: name, Email: email}, token)
	return map[string]string{"userId": userID, "tenantId": tenantID}, nil
}

func (s *Service) VerifyEmail(ctx context.Context, token string) (map[string]bool, error) {
	if err := s.repo.VerifyEmail(ctx, crypto.SHA256(token)); err != nil {
		return nil, err
	}
	return map[string]bool{"verified": true}, nil
}

func (s *Service) ResendVerification(ctx context.Context, email string) (map[string]string, error) {
	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}

	recipient, err := s.repo.ReplaceVerificationToken(ctx, ResendRecord{
		Email:          email,
		TokenHash:      tokenHash,
		TokenExpiresAt: time.Now().UTC().Add(verificationTTL),
	})
	if err != nil {
		return nil, err
	}

	if recipient != nil {
		s.sendVerificationEmail(ctx, *recipient, token)
	}
	return map[string]string{"message": ResendVerificationMessage}, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (*SessionResponse, error) {
	user, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if user != nil && user.LockedUntil != nil && user.LockedUntil.After(now) {
		retryAfter := int(math.Ceil(user.LockedUntil.Sub(now).Seconds()))
		return nil, httpx.NewError(http.StatusLocked, "ACCOUNT_LOCKED", "Cuenta bloqueada temporalmente", map[string]int{
			"retryAfter": retryAfter,
		})
	}

	if user == nil {
		return nil, invalidCredentials()
	}

	if user.EmailVerifiedAt == nil {
		return nil, httpx.NewError(http.StatusForbidden, "EMAIL_NOT_VERIFIED", "Verifica tu email antes de entrar")
	}

	valid, err := crypto.VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		if recErr := s.repo.RecordFailedLogin(ctx, user.ID); recErr != nil {
			s.logger.Error("record failed login", "error", recErr)
		}
		return nil, invalidCredentials()
	}

	memberships, err := s.repo.MembershipsOf(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	active, ok := PickActiveTenant(user.LastTenantID, memberships)
	if !ok {
		return nil, invalidCredentials()
	}
	if active.TenantStatus != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	if err := s.repo.RecordSuccessfulLogin(ctx, user.ID, active.TenantID); err != nil {
		return nil, err
	}

	familyID := uuid.NewString()
	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateRefreshToken(ctx, RefreshRecord{
		UserID:    user.ID,
		TenantID:  active.TenantID,
		FamilyID:  familyID,
		TokenHash: tokenHash,
		ExpiresAt: time.Now().UTC().Add(refreshTTL),
	}); err != nil {
		return nil, err
	}

	return s.buildSession(ctx, user.ID, active, memberships, familyID, token)
}

func (s *Service) Refresh(ctx context.Context, refreshToken string) (*SessionResponse, error) {
	newToken, newTokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}

	res, err := s.repo.RotateRefreshToken(ctx, crypto.SHA256(refreshToken), newTokenHash, time.Now().UTC().Add(refreshTTL))
	if err != nil {
		return nil, err
	}

	switch res.Status {
	case "invalid":
		return nil, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "La sesión no es válida; inicia sesión de nuevo")
	case "expired":
		return nil, httpx.NewError(http.StatusUnauthorized, "TOKEN_EXPIRED", "La sesión ha caducado; inicia sesión de nuevo")
	case "not_member":
		return nil, httpx.NewError(http.StatusForbidden, "NOT_A_MEMBER", "Ya no perteneces a este tenant")
	case "tenant_suspended":
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	memberships, err := s.repo.MembershipsOf(ctx, res.UserID)
	if err != nil {
		return nil, err
	}
	var active *MembershipInfo
	for i := range memberships {
		if memberships[i].TenantID == res.TenantID {
			active = &memberships[i]
			break
		}
	}
	if active == nil {
		return nil, httpx.NewError(http.StatusForbidden, "NOT_A_MEMBER", "Ya no perteneces a este tenant")
	}

	return s.buildSession(ctx, res.UserID, *active, memberships, res.FamilyID, newToken)
}

func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	return s.repo.RevokeFamilyByTokenHash(ctx, crypto.SHA256(refreshToken))
}

func (s *Service) SwitchTenant(ctx context.Context, authCtx middleware.AuthContext, targetTenantID string) (*SessionResponse, error) {
	memberships, err := s.repo.MembershipsOf(ctx, authCtx.UserID)
	if err != nil {
		return nil, err
	}
	var active *MembershipInfo
	for i := range memberships {
		if memberships[i].TenantID == targetTenantID {
			active = &memberships[i]
			break
		}
	}
	if active == nil {
		return nil, httpx.NewError(http.StatusForbidden, "NOT_A_MEMBER", "No perteneces a este tenant")
	}
	if active.TenantStatus != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	newFamilyID := uuid.NewString()
	newToken, newTokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}

	if err := s.repo.SwitchTenant(ctx, authCtx.UserID, authCtx.SessionID, newFamilyID, targetTenantID, newTokenHash, time.Now().UTC().Add(refreshTTL)); err != nil {
		return nil, err
	}

	return s.buildSession(ctx, authCtx.UserID, *active, memberships, newFamilyID, newToken)
}

func (s *Service) ForgotPassword(ctx context.Context, email string) (map[string]string, error) {
	token, tokenHash, err := crypto.CreateOpaqueToken()
	if err != nil {
		return nil, err
	}

	recipient, err := s.repo.CreatePasswordResetToken(ctx, email, tokenHash, time.Now().UTC().Add(passwordResetTTL))
	if err != nil {
		return nil, err
	}
	if recipient != nil {
		s.sendPasswordResetEmail(ctx, *recipient, token)
	}
	return map[string]string{"message": ForgotPasswordMessage}, nil
}

func (s *Service) ResetPassword(ctx context.Context, token, newPassword string) (map[string]bool, error) {
	newPasswordHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return nil, err
	}
	if err := s.repo.ResetPassword(ctx, crypto.SHA256(token), newPasswordHash, func(currentHash string) (bool, error) {
		ok, err := crypto.VerifyPassword(currentHash, newPassword)
		if err != nil {
			return false, nil
		}
		return ok, nil
	}); err != nil {
		return nil, err
	}
	return map[string]bool{"reset": true}, nil
}

func (s *Service) Me(ctx context.Context, authCtx middleware.AuthContext) (*ProfileResponse, error) {
	user, err := s.repo.FindUserByID(ctx, authCtx.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "La sesión no es válida")
	}

	memberships, err := s.repo.MembershipsOf(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	var active *MembershipInfo
	for i := range memberships {
		if memberships[i].TenantID == authCtx.TenantID {
			active = &memberships[i]
			break
		}
	}
	if active == nil {
		return nil, httpx.NewError(http.StatusForbidden, "NOT_A_MEMBER", "Ya no perteneces a este tenant")
	}
	if active.TenantStatus != "active" {
		return nil, httpx.NewError(http.StatusForbidden, "TENANT_SUSPENDED", "El tenant está suspendido")
	}

	perms, err := s.repo.PermissionsOf(ctx, active.RoleID)
	if err != nil {
		return nil, err
	}

	profileMemberships := make([]ProfileMembership, len(memberships))
	for i, m := range memberships {
		profileMemberships[i] = ProfileMembership{
			TenantID:   m.TenantID,
			TenantName: m.TenantName,
			RoleName:   m.RoleName,
		}
	}

	return &ProfileResponse{
		User: *user,
		ActiveTenant: ProfileActiveTenant{
			ID:          active.TenantID,
			Name:        active.TenantName,
			Role:        RoleRef{ID: active.RoleID, Name: active.RoleName},
			Permissions: perms,
		},
		Memberships: profileMemberships,
	}, nil
}

func (s *Service) UpdateProfile(ctx context.Context, userID, name string) (map[string]UserProfileRecord, error) {
	user, err := s.repo.UpdateProfile(ctx, userID, name)
	if err != nil {
		return nil, err
	}
	return map[string]UserProfileRecord{"user": *user}, nil
}

func (s *Service) ChangePassword(ctx context.Context, authCtx middleware.AuthContext, currentPassword, newPassword string) error {
	if currentPassword == newPassword {
		return httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La nueva contraseña debe ser diferente a la actual")
	}
	newPasswordHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	return s.repo.ChangePassword(
		ctx,
		authCtx.UserID,
		authCtx.SessionID,
		newPasswordHash,
		func(currentHash string) (bool, error) {
			ok, err := crypto.VerifyPassword(currentHash, currentPassword)
			if err != nil {
				return false, nil
			}
			return ok, nil
		},
		func(currentHash string) (bool, error) {
			ok, err := crypto.VerifyPassword(currentHash, newPassword)
			if err != nil {
				return false, nil
			}
			return ok, nil
		},
	)
}

func (s *Service) buildSession(
	ctx context.Context,
	userID string,
	active MembershipInfo,
	memberships []MembershipInfo,
	familyID, refreshToken string,
) (*SessionResponse, error) {
	perms, err := s.repo.PermissionsOf(ctx, active.RoleID)
	if err != nil {
		return nil, err
	}
	accessToken, err := s.jwt.Sign(userID, active.TenantID, familyID)
	if err != nil {
		return nil, err
	}

	sessionMemberships := make([]SessionMembership, len(memberships))
	for i, m := range memberships {
		sessionMemberships[i] = SessionMembership{
			TenantID:   m.TenantID,
			TenantName: m.TenantName,
			RoleID:     m.RoleID,
			RoleName:   m.RoleName,
		}
	}

	return &SessionResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    s.jwtAccessTTL,
		ActiveTenant: ActiveTenantSession{
			ID:          active.TenantID,
			Name:        active.TenantName,
			Role:        active.RoleName,
			Permissions: perms,
		},
		Memberships: sessionMemberships,
	}, nil
}

func invalidCredentials() *httpx.ApiError {
	return httpx.NewError(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Email o contraseña incorrectos")
}

func (s *Service) sendVerificationEmail(ctx context.Context, recipient MailRecipient, token string) {
	url := s.appURL + "/verificar-email?token=" + token
	if err := s.mailer.Send(ctx, mail.Message{
		ToName:   recipient.Name,
		ToEmail:  recipient.Email,
		Subject:  "Verifica tu email en ObraFlow",
		Template: "verify-email",
		Data: struct {
			Name string
			URL  string
		}{Name: recipient.Name, URL: url},
	}); err != nil {
		s.logger.Error("No se pudo enviar la verificación", "email", recipient.Email, "error", err)
	}
}

func (s *Service) sendPasswordResetEmail(ctx context.Context, recipient MailRecipient, token string) {
	url := s.appURL + "/restablecer-password?token=" + token
	if err := s.mailer.Send(ctx, mail.Message{
		ToName:   recipient.Name,
		ToEmail:  recipient.Email,
		Subject:  "Restablece tu contraseña en ObraFlow",
		Template: "reset-password",
		Data: struct {
			Name string
			URL  string
		}{Name: recipient.Name, URL: url},
	}); err != nil {
		s.logger.Error("No se pudo enviar la recuperación", "email", recipient.Email, "error", err)
	}
}
