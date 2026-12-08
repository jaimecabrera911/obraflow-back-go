package crypto

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AccessClaims are the JWT claims carried by ObraFlow access tokens.
type AccessClaims struct {
	TenantID  string `json:"tid"`
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

var (
	// ErrTokenExpired indicates the token was valid but is past its expiration time.
	ErrTokenExpired = errors.New("token expired")
	// ErrTokenInvalid indicates the token is malformed, unsigned, or fails claims validation.
	ErrTokenInvalid = errors.New("token invalid")
)

// JWTManager signs and verifies HS256 access tokens.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
}

// NewJWTManager builds a JWTManager with secret and access TTL in seconds.
func NewJWTManager(secret string, ttlSeconds int) *JWTManager {
	return &JWTManager{
		secret: []byte(secret),
		ttl:    time.Duration(ttlSeconds) * time.Second,
	}
}

// Sign creates a signed HS256 JWT for userID, tenantID, and sessionID.
func (m *JWTManager) Sign(userID, tenantID, sessionID string) (string, error) {
	now := time.Now().UTC()
	claims := AccessClaims{
		TenantID:  tenantID,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			Issuer:    "obraflow",
			Audience:  jwt.ClaimStrings{"obraflow"},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(m.secret)
}

// Verify parses and validates an access token, returning ErrTokenExpired or ErrTokenInvalid on failure.
func (m *JWTManager) Verify(tokenString string) (*AccessClaims, error) {
	claims := &AccessClaims{}
	token, err := jwt.ParseWithClaims(
		tokenString,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, ErrTokenInvalid
			}
			return m.secret, nil
		},
		jwt.WithIssuer("obraflow"),
		jwt.WithAudience("obraflow"),
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrTokenExpired
		}
		return nil, ErrTokenInvalid
	}
	if !token.Valid || claims.Subject == "" || claims.TenantID == "" {
		return nil, ErrTokenInvalid
	}
	return claims, nil
}
