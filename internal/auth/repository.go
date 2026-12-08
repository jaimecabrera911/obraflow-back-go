package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"obraflow-back/internal/httpx"
)

const (
	verificationType  = "email_verification"
	passwordResetType = "password_reset"
	resendCooldown    = 5 * time.Minute
	resendHourlyLimit = 3
	maxFailedAttempts = 5
	lockDuration      = 15 * time.Minute
)

type RegisterRecord struct {
	Name           string
	Email          string
	PasswordHash   string
	TenantName     string
	TokenHash      string
	TokenExpiresAt time.Time
}

type ResendRecord struct {
	Email          string
	TokenHash      string
	TokenExpiresAt time.Time
}

type MembershipInfo struct {
	TenantID     string
	TenantName   string
	TenantStatus string
	RoleID       string
	RoleName     string
}

type RefreshRecord struct {
	UserID    string
	TenantID  string
	FamilyID  string
	TokenHash string
	ExpiresAt time.Time
}

type RotateRefreshResult struct {
	Status   string // rotated, invalid, expired, not_member, tenant_suspended
	UserID   string
	TenantID string
	FamilyID string
}

type UserAuthRecord struct {
	ID                  string
	Email               string
	Name                string
	PasswordHash        string
	EmailVerifiedAt     *time.Time
	FailedLoginAttempts int
	LockedUntil         *time.Time
	LastTenantID        *string
}

type UserProfileRecord struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Email           string `json:"email"`
	IsPlatformAdmin bool   `json:"isPlatformAdmin"`
}

type MailRecipient struct {
	Name  string
	Email string
}

type Repository interface {
	Register(ctx context.Context, input RegisterRecord) (userID, tenantID string, err error)
	VerifyEmail(ctx context.Context, tokenHash string) error
	ReplaceVerificationToken(ctx context.Context, input ResendRecord) (*MailRecipient, error)
	FindUserByID(ctx context.Context, userID string) (*UserProfileRecord, error)
	FindByEmail(ctx context.Context, email string) (*UserAuthRecord, error)
	MembershipsOf(ctx context.Context, userID string) ([]MembershipInfo, error)
	PermissionsOf(ctx context.Context, roleID string) ([]string, error)
	RecordFailedLogin(ctx context.Context, userID string) error
	RecordSuccessfulLogin(ctx context.Context, userID, tenantID string) error
	CreateRefreshToken(ctx context.Context, input RefreshRecord) error
	RotateRefreshToken(ctx context.Context, tokenHash, newTokenHash string, newExpiresAt time.Time) (RotateRefreshResult, error)
	RevokeFamilyByTokenHash(ctx context.Context, tokenHash string) error
	SwitchTenant(ctx context.Context, userID, oldFamilyID, newFamilyID, targetTenantID, newTokenHash string, newExpiresAt time.Time) error
	CreatePasswordResetToken(ctx context.Context, email, tokenHash string, expiresAt time.Time) (*MailRecipient, error)
	ResetPassword(ctx context.Context, tokenHash, newPasswordHash string, checkMatch func(currentHash string) (bool, error)) error
	UpdateProfile(ctx context.Context, userID, name string) (*UserProfileRecord, error)
	ChangePassword(ctx context.Context, userID, currentSessionID, newPasswordHash string, verifyCurrent, checkMatch func(currentHash string) (bool, error)) error
}

type PGRepository struct {
	pool *pgxpool.Pool
}

func NewPGRepository(pool *pgxpool.Pool) *PGRepository {
	return &PGRepository{pool: pool}
}

func (r *PGRepository) Register(ctx context.Context, input RegisterRecord) (string, string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tenantID string
	if err := tx.QueryRow(ctx,
		`INSERT INTO tenants (name) VALUES ($1) RETURNING id`,
		input.TenantName,
	).Scan(&tenantID); err != nil {
		return "", "", err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO branches (tenant_id, name, code, is_default, status) VALUES ($1, 'Casa Matriz', 'MATRIZ', true, 'active')`,
		tenantID,
	); err != nil {
		return "", "", err
	}

	var ownerRoleID string
	for _, sysRole := range SystemRoles {
		var roleID string
		if err := tx.QueryRow(ctx,
			`INSERT INTO roles (tenant_id, name, is_system) VALUES ($1, $2, true) RETURNING id`,
			tenantID, sysRole.Name,
		).Scan(&roleID); err != nil {
			return "", "", err
		}
		if len(sysRole.Permissions) > 0 {
			if _, err := tx.Exec(ctx,
				`INSERT INTO role_permissions (role_id, permission_key) SELECT $1, unnest($2::text[])`,
				roleID, sysRole.Permissions,
			); err != nil {
				return "", "", err
			}
		}
		if sysRole.Name == "owner" {
			ownerRoleID = roleID
		}
	}

	var userID string
	err = tx.QueryRow(ctx,
		`INSERT INTO users (email, name, password_hash, last_tenant_id) VALUES ($1, $2, $3, $4) RETURNING id`,
		input.Email, input.Name, input.PasswordHash, tenantID,
	).Scan(&userID)
	if err != nil {
		if httpx.IsUniqueViolation(err) {
			return "", "", httpx.NewError(http.StatusConflict, "CONFLICT", "El email ya está registrado")
		}
		return "", "", err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO memberships (tenant_id, user_id, role_id) VALUES ($1, $2, $3)`,
		tenantID, userID, ownerRoleID,
	); err != nil {
		return "", "", err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO one_time_tokens (user_id, type, token_hash, expires_at) VALUES ($1, $2, $3, $4)`,
		userID, verificationType, input.TokenHash, input.TokenExpiresAt,
	); err != nil {
		return "", "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return userID, tenantID, nil
}

func (r *PGRepository) VerifyEmail(ctx context.Context, tokenHash string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID, userID string
	var expiresAt time.Time
	var usedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, expires_at, used_at
		FROM one_time_tokens
		WHERE token_hash = $1 AND type = $2
		FOR UPDATE
	`, tokenHash, verificationType).Scan(&tokenID, &userID, &expiresAt, &usedAt)
	if errors.Is(err, pgx.ErrNoRows) || usedAt != nil {
		return httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	if !expiresAt.After(now) {
		return httpx.NewError(http.StatusBadRequest, "TOKEN_EXPIRED", "El enlace ha caducado; pide uno nuevo")
	}

	if _, err := tx.Exec(ctx, `UPDATE one_time_tokens SET used_at = $1 WHERE id = $2`, now, tokenID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email_verified_at = $1 WHERE id = $2`, now, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PGRepository) ReplaceVerificationToken(ctx context.Context, input ResendRecord) (*MailRecipient, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID, name, email string
	var emailVerifiedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, name, email, email_verified_at
		FROM users
		WHERE email = $1
		FOR UPDATE
	`, input.Email).Scan(&userID, &name, &email, &emailVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) || emailVerifiedAt != nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	rows, err := tx.Query(ctx, `
		SELECT created_at
		FROM one_time_tokens
		WHERE user_id = $1 AND type = $2 AND created_at >= $3
		ORDER BY created_at DESC
		LIMIT $4
	`, userID, verificationType, now.Add(-time.Hour), resendHourlyLimit)
	if err != nil {
		return nil, err
	}
	var recent []time.Time
	for rows.Next() {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		recent = append(recent, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(recent) >= resendHourlyLimit {
		return nil, httpx.NewError(http.StatusTooManyRequests, "RATE_LIMITED", "Demasiados reenvíos; intenta en una hora")
	}
	if len(recent) > 0 && now.Sub(recent[0]) < resendCooldown {
		return nil, httpx.NewError(http.StatusTooManyRequests, "RATE_LIMITED", "Espera unos minutos antes de pedir otro correo")
	}

	if _, err := tx.Exec(ctx, `
		UPDATE one_time_tokens SET used_at = $1
		WHERE user_id = $2 AND type = $3 AND used_at IS NULL
	`, now, userID, verificationType); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO one_time_tokens (user_id, type, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, userID, verificationType, input.TokenHash, input.TokenExpiresAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &MailRecipient{Name: name, Email: email}, nil
}

func (r *PGRepository) FindUserByID(ctx context.Context, userID string) (*UserProfileRecord, error) {
	var u UserProfileRecord
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, email, is_platform_admin
		FROM users WHERE id = $1
	`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.IsPlatformAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *PGRepository) FindByEmail(ctx context.Context, email string) (*UserAuthRecord, error) {
	var u UserAuthRecord
	err := r.pool.QueryRow(ctx, `
		SELECT id, email, name, password_hash, email_verified_at, failed_login_attempts, locked_until, last_tenant_id
		FROM users WHERE email = $1
	`, email).Scan(
		&u.ID, &u.Email, &u.Name, &u.PasswordHash,
		&u.EmailVerifiedAt, &u.FailedLoginAttempts, &u.LockedUntil, &u.LastTenantID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *PGRepository) MembershipsOf(ctx context.Context, userID string) ([]MembershipInfo, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, t.name, t.status, r.id, r.name
		FROM memberships m
		INNER JOIN tenants t ON t.id = m.tenant_id
		INNER JOIN roles r ON r.id = m.role_id
		WHERE m.user_id = $1
		ORDER BY m.created_at
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]MembershipInfo, 0)
	for rows.Next() {
		var m MembershipInfo
		if err := rows.Scan(&m.TenantID, &m.TenantName, &m.TenantStatus, &m.RoleID, &m.RoleName); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *PGRepository) PermissionsOf(ctx context.Context, roleID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT permission_key FROM role_permissions WHERE role_id = $1`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	perms := make([]string, 0)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		perms = append(perms, p)
	}
	return perms, rows.Err()
}

func (r *PGRepository) RecordFailedLogin(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET failed_login_attempts = CASE WHEN failed_login_attempts + 1 >= $1 THEN 0 ELSE failed_login_attempts + 1 END,
		    locked_until = CASE WHEN failed_login_attempts + 1 >= $1 THEN now() + ($2 * interval '1 millisecond') ELSE locked_until END
		WHERE id = $3
	`, maxFailedAttempts, lockDuration.Milliseconds(), userID)
	return err
}

func (r *PGRepository) RecordSuccessfulLogin(ctx context.Context, userID, tenantID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users
		SET failed_login_attempts = 0, locked_until = NULL, last_tenant_id = $1, updated_at = $2
		WHERE id = $3
	`, tenantID, time.Now().UTC(), userID)
	return err
}

func (r *PGRepository) CreateRefreshToken(ctx context.Context, input RefreshRecord) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO refresh_tokens (user_id, tenant_id, family_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, input.UserID, input.TenantID, input.FamilyID, input.TokenHash, input.ExpiresAt)
	return err
}

func (r *PGRepository) RotateRefreshToken(ctx context.Context, tokenHash, newTokenHash string, newExpiresAt time.Time) (RotateRefreshResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RotateRefreshResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID, userID, familyID string
	var tenantID *string
	var expiresAt time.Time
	var revokedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, tenant_id, family_id, expires_at, revoked_at
		FROM refresh_tokens
		WHERE token_hash = $1
		FOR UPDATE
	`, tokenHash).Scan(&tokenID, &userID, &tenantID, &familyID, &expiresAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateRefreshResult{Status: "invalid"}, nil
	}
	if err != nil {
		return RotateRefreshResult{}, err
	}

	now := time.Now().UTC()
	if revokedAt != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE refresh_tokens SET revoked_at = $1
			WHERE family_id = $2 AND revoked_at IS NULL
		`, now, familyID); err != nil {
			return RotateRefreshResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return RotateRefreshResult{}, err
		}
		return RotateRefreshResult{Status: "invalid"}, nil
	}

	if !expiresAt.After(now) {
		return RotateRefreshResult{Status: "expired"}, nil
	}

	var emailVerifiedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT email_verified_at FROM users WHERE id = $1`, userID).Scan(&emailVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) || emailVerifiedAt == nil || tenantID == nil {
		return RotateRefreshResult{Status: "invalid"}, nil
	}
	if err != nil {
		return RotateRefreshResult{}, err
	}

	var tenantStatus string
	err = tx.QueryRow(ctx, `
		SELECT t.status
		FROM memberships m
		INNER JOIN tenants t ON t.id = m.tenant_id
		WHERE m.user_id = $1 AND m.tenant_id = $2
	`, userID, *tenantID).Scan(&tenantStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return RotateRefreshResult{Status: "not_member"}, nil
	}
	if err != nil {
		return RotateRefreshResult{}, err
	}
	if tenantStatus != "active" {
		return RotateRefreshResult{Status: "tenant_suspended"}, nil
	}

	var newID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO refresh_tokens (user_id, tenant_id, family_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, userID, *tenantID, familyID, newTokenHash, newExpiresAt).Scan(&newID); err != nil {
		return RotateRefreshResult{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $1, replaced_by_id = $2 WHERE id = $3
	`, now, newID, tokenID); err != nil {
		return RotateRefreshResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return RotateRefreshResult{}, err
	}

	return RotateRefreshResult{
		Status:   "rotated",
		UserID:   userID,
		TenantID: *tenantID,
		FamilyID: familyID,
	}, nil
}

func (r *PGRepository) RevokeFamilyByTokenHash(ctx context.Context, tokenHash string) error {
	var familyID string
	err := r.pool.QueryRow(ctx, `SELECT family_id FROM refresh_tokens WHERE token_hash = $1`, tokenHash).Scan(&familyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $1
		WHERE family_id = $2 AND revoked_at IS NULL
	`, time.Now().UTC(), familyID)
	return err
}

func (r *PGRepository) SwitchTenant(ctx context.Context, userID, oldFamilyID, newFamilyID, targetTenantID, newTokenHash string, newExpiresAt time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $1
		WHERE family_id = $2 AND revoked_at IS NULL
	`, now, oldFamilyID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users SET last_tenant_id = $1, updated_at = $2 WHERE id = $3
	`, targetTenantID, now, userID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO refresh_tokens (user_id, tenant_id, family_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, userID, targetTenantID, newFamilyID, newTokenHash, newExpiresAt); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *PGRepository) CreatePasswordResetToken(ctx context.Context, email, tokenHash string, expiresAt time.Time) (*MailRecipient, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID, name, userEmail string
	var emailVerifiedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, name, email, email_verified_at
		FROM users WHERE email = $1 FOR UPDATE
	`, email).Scan(&userID, &name, &userEmail, &emailVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) || emailVerifiedAt == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE one_time_tokens SET used_at = $1
		WHERE user_id = $2 AND type = $3 AND used_at IS NULL
	`, now, userID, passwordResetType); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO one_time_tokens (user_id, type, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, userID, passwordResetType, tokenHash, expiresAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &MailRecipient{Name: name, Email: userEmail}, nil
}

func (r *PGRepository) ResetPassword(ctx context.Context, tokenHash, newPasswordHash string, checkMatch func(currentHash string) (bool, error)) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tokenID, userID string
	var expiresAt time.Time
	var usedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, expires_at, used_at
		FROM one_time_tokens
		WHERE token_hash = $1 AND type = $2
		FOR UPDATE
	`, tokenHash, passwordResetType).Scan(&tokenID, &userID, &expiresAt, &usedAt)
	if errors.Is(err, pgx.ErrNoRows) || usedAt != nil {
		return httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	if !expiresAt.After(now) {
		return httpx.NewError(http.StatusBadRequest, "TOKEN_EXPIRED", "El enlace ha caducado; pide uno nuevo")
	}

	var currentHash string
	err = tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&currentHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NewError(http.StatusBadRequest, "TOKEN_INVALID", "El enlace no es válido")
	}
	if err != nil {
		return err
	}

	matched, err := checkMatch(currentHash)
	if err != nil {
		return err
	}
	if matched {
		return httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La nueva contraseña no puede ser igual a la actual")
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET password_hash = $1, failed_login_attempts = 0, locked_until = NULL, updated_at = $2
		WHERE id = $3
	`, newPasswordHash, now, userID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `UPDATE one_time_tokens SET used_at = $1 WHERE id = $2`, now, tokenID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $1
		WHERE user_id = $2 AND revoked_at IS NULL
	`, now, userID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *PGRepository) UpdateProfile(ctx context.Context, userID, name string) (*UserProfileRecord, error) {
	var u UserProfileRecord
	err := r.pool.QueryRow(ctx, `
		UPDATE users SET name = $1, updated_at = $2
		WHERE id = $3
		RETURNING id, name, email, is_platform_admin
	`, name, time.Now().UTC(), userID).Scan(&u.ID, &u.Name, &u.Email, &u.IsPlatformAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "La sesión no es válida")
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *PGRepository) ChangePassword(
	ctx context.Context,
	userID, currentSessionID, newPasswordHash string,
	verifyCurrent, checkMatch func(currentHash string) (bool, error),
) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentHash string
	err = tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&currentHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NewError(http.StatusUnauthorized, "TOKEN_INVALID", "La sesión no es válida")
	}
	if err != nil {
		return err
	}

	ok, err := verifyCurrent(currentHash)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La contraseña actual es incorrecta")
	}

	same, err := checkMatch(currentHash)
	if err != nil {
		return err
	}
	if same {
		return httpx.NewError(http.StatusBadRequest, "VALIDATION_ERROR", "La nueva contraseña debe ser diferente a la actual")
	}

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = $2 WHERE id = $3`, newPasswordHash, now, userID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = $1
		WHERE user_id = $2 AND family_id <> $3 AND revoked_at IS NULL
	`, now, userID, currentSessionID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
