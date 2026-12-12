package auth

import (
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AccessTokenTTL is the access JWT's lifetime (ADR-0019): short enough that
// a revoked permission or a compromised token stops mattering quickly,
// since authorization is still checked per-request, not read off the token.
const AccessTokenTTL = 15 * time.Minute

// AccessTokenIssuer mints and verifies the backend's own access JWT
// (ADR-0019, ADR-0029): identity only (the user id as subject), no roles or
// permissions in the payload.
type AccessTokenIssuer struct {
	secret []byte
}

func NewAccessTokenIssuer(secret string) *AccessTokenIssuer {
	return &AccessTokenIssuer{secret: []byte(secret)}
}

// Issue mints a new access token for the given user id.
func (i *AccessTokenIssuer) Issue(userID string) (string, error) {
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Subject:   userID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenTTL)),
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("signing access token: %w", err)
	}
	return signed, nil
}

// Verify checks the access token's signature and expiry and returns the
// user id it was issued for.
func (i *AccessTokenIssuer) Verify(tokenString string) (string, error) {
	var claims jwt.RegisteredClaims

	_, err := jwt.ParseWithClaims(tokenString, &claims, func(t *jwt.Token) (interface{}, error) {
		return i.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		return "", fmt.Errorf("parsing access token: %w", err)
	}
	if claims.Subject == "" {
		return "", fmt.Errorf("access token missing subject")
	}

	return claims.Subject, nil
}
