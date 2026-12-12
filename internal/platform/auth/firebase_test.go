package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testProjectID = "nodora-test"

// signTestToken mints a Firebase-shaped ID token signed with a locally
// generated key, so parseFirebaseToken's claim validation can be tested
// without calling Google's live JWKS endpoint.
func signTestToken(t *testing.T, key *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("signing test token: %v", err)
	}
	return signed
}

func validClaims() jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss":   "https://securetoken.google.com/" + testProjectID,
		"aud":   testProjectID,
		"sub":   "firebase-uid-123",
		"email": "driver@example.com",
		"name":  "Driver Example",
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
}

func TestParseFirebaseToken_Valid(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating test key: %v", err)
	}
	keys := map[string]*rsa.PublicKey{"test-kid": &key.PublicKey}

	token := signTestToken(t, key, "test-kid", validClaims())

	identity, err := parseFirebaseToken(token, testProjectID, keys)
	if err != nil {
		t.Fatalf("parseFirebaseToken: %v", err)
	}
	if identity.UID != "firebase-uid-123" {
		t.Errorf("UID = %q, want %q", identity.UID, "firebase-uid-123")
	}
	if identity.Email != "driver@example.com" {
		t.Errorf("Email = %q, want %q", identity.Email, "driver@example.com")
	}
}

func TestParseFirebaseToken_RejectsWrongIssuer(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	keys := map[string]*rsa.PublicKey{"test-kid": &key.PublicKey}

	claims := validClaims()
	claims["iss"] = "https://securetoken.google.com/some-other-project"
	token := signTestToken(t, key, "test-kid", claims)

	if _, err := parseFirebaseToken(token, testProjectID, keys); err == nil {
		t.Error("parseFirebaseToken accepted a token for another project's issuer, want error")
	}
}

func TestParseFirebaseToken_RejectsWrongAudience(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	keys := map[string]*rsa.PublicKey{"test-kid": &key.PublicKey}

	claims := validClaims()
	claims["aud"] = "some-other-project"
	token := signTestToken(t, key, "test-kid", claims)

	if _, err := parseFirebaseToken(token, testProjectID, keys); err == nil {
		t.Error("parseFirebaseToken accepted a token for another project's audience, want error")
	}
}

func TestParseFirebaseToken_RejectsExpiredToken(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	keys := map[string]*rsa.PublicKey{"test-kid": &key.PublicKey}

	claims := validClaims()
	claims["exp"] = time.Now().Add(-time.Hour).Unix()
	token := signTestToken(t, key, "test-kid", claims)

	if _, err := parseFirebaseToken(token, testProjectID, keys); err == nil {
		t.Error("parseFirebaseToken accepted an expired token, want error")
	}
}

func TestParseFirebaseToken_RejectsUnknownKeyID(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	keys := map[string]*rsa.PublicKey{"a-different-kid": &key.PublicKey}

	token := signTestToken(t, key, "test-kid", validClaims())

	if _, err := parseFirebaseToken(token, testProjectID, keys); err == nil {
		t.Error("parseFirebaseToken accepted a token signed with an unknown key id, want error")
	}
}

func TestParseFirebaseToken_RejectsForgedSignature(t *testing.T) {
	legitimateKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	attackerKey, _ := rsa.GenerateKey(rand.Reader, 2048)

	// The verifier only trusts the legitimate key for this kid, but the
	// token is signed by a different (attacker-controlled) key.
	keys := map[string]*rsa.PublicKey{"test-kid": &legitimateKey.PublicKey}
	forged := signTestToken(t, attackerKey, "test-kid", validClaims())

	if _, err := parseFirebaseToken(forged, testProjectID, keys); err == nil {
		t.Error("parseFirebaseToken accepted a token forged with the wrong private key, want error")
	}
}
