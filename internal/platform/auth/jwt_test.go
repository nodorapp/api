package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestAccessTokenIssuer_IssueAndVerify(t *testing.T) {
	issuer := NewAccessTokenIssuer("test-secret")

	token, err := issuer.Issue("user-123")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	userID, err := issuer.Verify(token)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if userID != "user-123" {
		t.Errorf("Verify returned %q, want %q", userID, "user-123")
	}
}

func TestAccessTokenIssuer_RejectsWrongSecret(t *testing.T) {
	token, err := NewAccessTokenIssuer("secret-a").Issue("user-123")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	if _, err := NewAccessTokenIssuer("secret-b").Verify(token); err == nil {
		t.Error("Verify succeeded with the wrong secret, want error")
	}
}

func TestAccessTokenIssuer_RejectsExpiredToken(t *testing.T) {
	issuer := NewAccessTokenIssuer("test-secret")

	claims := jwt.RegisteredClaims{
		Subject:   "user-123",
		IssuedAt:  jwt.NewNumericDate(time.Now().Add(-1 * time.Hour)),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-1 * time.Minute)),
	}
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(issuer.secret)
	if err != nil {
		t.Fatalf("signing expired token: %v", err)
	}

	if _, err := issuer.Verify(expired); err == nil {
		t.Error("Verify succeeded on an expired token, want error")
	}
}

func TestAccessTokenIssuer_RejectsWrongSigningMethod(t *testing.T) {
	issuer := NewAccessTokenIssuer("test-secret")

	// A token signed with "none" must never be accepted, regardless of secret.
	claims := jwt.RegisteredClaims{Subject: "user-123"}
	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("signing unsigned token: %v", err)
	}

	if _, err := issuer.Verify(unsigned); err == nil {
		t.Error("Verify accepted an unsigned (alg=none) token, want error")
	}
}
