package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"obraflow-back/internal/auth"
	"obraflow-back/internal/crypto"
	"obraflow-back/internal/db"
)

func CreatePlatformAdmin(ctx context.Context, pool *pgxpool.Pool, email, password string) (string, string, error) {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" || password == "" {
		return "", "", errors.New("PLATFORM_ADMIN_EMAIL and PLATFORM_ADMIN_PASSWORD environment variables are required")
	}

	passwordHash, err := crypto.HashPassword(password)
	if err != nil {
		return "", "", err
	}

	now := time.Now().UTC()
	var userID string
	var emailVerifiedAt *time.Time
	err = pool.QueryRow(ctx, `SELECT id, email_verified_at FROM users WHERE email = $1`, normalized).
		Scan(&userID, &emailVerifiedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}

	if errors.Is(err, pgx.ErrNoRows) {
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (email, name, password_hash, is_platform_admin, email_verified_at)
			VALUES ($1, 'Platform Admin', $2, true, $3)
			RETURNING id
		`, normalized, passwordHash, now).Scan(&userID); err != nil {
			return "", "", err
		}
	} else {
		verified := now
		if emailVerifiedAt != nil {
			verified = *emailVerifiedAt
		}
		if _, err := pool.Exec(ctx, `
			UPDATE users
			SET is_platform_admin = true, password_hash = $1, email_verified_at = $2, updated_at = $3
			WHERE id = $4
		`, passwordHash, verified, now, userID); err != nil {
			return "", "", err
		}
	}

	var hasMemberships bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM memberships WHERE user_id = $1)`, userID).Scan(&hasMemberships); err != nil {
		return "", "", err
	}

	if !hasMemberships {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return "", "", err
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var tenantID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO tenants (name, status) VALUES ('Plataforma ObraFlow', 'active') RETURNING id
		`).Scan(&tenantID); err != nil {
			return "", "", err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO branches (tenant_id, name, code, is_default, status)
			VALUES ($1, 'Casa Matriz', 'MATRIZ', true, 'active')
		`, tenantID); err != nil {
			return "", "", err
		}

		var ownerRoleID string
		for _, sysRole := range auth.SystemRoles {
			var roleID string
			if err := tx.QueryRow(ctx, `
				INSERT INTO roles (tenant_id, name, is_system) VALUES ($1, $2, true) RETURNING id
			`, tenantID, sysRole.Name).Scan(&roleID); err != nil {
				return "", "", err
			}
			if len(sysRole.Permissions) > 0 {
				if _, err := tx.Exec(ctx, `
					INSERT INTO role_permissions (role_id, permission_key)
					SELECT $1, unnest($2::text[])
				`, roleID, sysRole.Permissions); err != nil {
					return "", "", err
				}
			}
			if sysRole.Name == "owner" {
				ownerRoleID = roleID
			}
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO memberships (tenant_id, user_id, role_id) VALUES ($1, $2, $3)
		`, tenantID, userID, ownerRoleID); err != nil {
			return "", "", err
		}

		if _, err := tx.Exec(ctx, `
			UPDATE users SET last_tenant_id = $1 WHERE id = $2
		`, tenantID, userID); err != nil {
			return "", "", err
		}

		if err := tx.Commit(ctx); err != nil {
			return "", "", err
		}
	}

	return userID, normalized, nil
}

func main() {
	if _, err := os.Stat(".env"); err == nil {
		_ = godotenv.Load(".env")
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(1)
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to connect to database: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	userID, email, err := CreatePlatformAdmin(ctx, pool, os.Getenv("PLATFORM_ADMIN_EMAIL"), os.Getenv("PLATFORM_ADMIN_PASSWORD"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create platform admin: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Platform admin ready: %s (%s)\n", email, userID)
}
