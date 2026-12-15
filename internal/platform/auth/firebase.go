package auth

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const googleCertsURL = "https://www.googleapis.com/robot/v1/metadata/x509/securetoken@system.gserviceaccount.com"

// FirebaseIdentity is the identity carried by a verified Firebase ID token.
type FirebaseIdentity struct {
	UID     string
	Email   string
	Name    string
	Picture string
}

// FirebaseVerifier verifies Firebase Auth ID tokens against Google's public
// JWKS. This only needs the public certificates, not Firebase Admin SDK
// service-account credentials — those are only required for admin-side
// actions (minting custom tokens, forced revocation), which ADR-0029's
// login-exchange flow doesn't need.
type FirebaseVerifier struct {
	projectID string
	client    *http.Client

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

func NewFirebaseVerifier(projectID string) *FirebaseVerifier {
	return &FirebaseVerifier{
		projectID: projectID,
		client:    &http.Client{Timeout: 5 * time.Second},
	}
}

// Verify checks the ID token's signature against Google's current public
// keys and validates its issuer, audience, and subject claims.
func (v *FirebaseVerifier) Verify(ctx context.Context, idToken string) (FirebaseIdentity, error) {
	keys, err := v.publicKeys(ctx)
	if err != nil {
		return FirebaseIdentity{}, fmt.Errorf("fetching firebase public keys: %w", err)
	}
	return parseFirebaseToken(idToken, v.projectID, keys)
}

// parseFirebaseToken is split out from Verify so the claim-validation logic
// can be unit-tested against an injected key set, without depending on
// Google's live JWKS endpoint.
func parseFirebaseToken(idToken, projectID string, keys map[string]*rsa.PublicKey) (FirebaseIdentity, error) {
	token, err := jwt.Parse(idToken, func(t *jwt.Token) (interface{}, error) {
		kid, _ := t.Header["kid"].(string)
		key, ok := keys[kid]
		if !ok {
			return nil, fmt.Errorf("unknown key id %q", kid)
		}
		return key, nil
	}, jwt.WithValidMethods([]string{"RS256"}))
	if err != nil {
		return FirebaseIdentity{}, fmt.Errorf("parsing id token: %w", err)
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return FirebaseIdentity{}, fmt.Errorf("unexpected claims type")
	}

	wantIssuer := "https://securetoken.google.com/" + projectID
	if iss, _ := claims["iss"].(string); iss != wantIssuer {
		return FirebaseIdentity{}, fmt.Errorf("unexpected issuer %q", iss)
	}
	if aud, _ := claims["aud"].(string); aud != projectID {
		return FirebaseIdentity{}, fmt.Errorf("unexpected audience %q", aud)
	}

	uid, _ := claims["sub"].(string)
	if uid == "" {
		return FirebaseIdentity{}, fmt.Errorf("missing sub claim")
	}
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	picture, _ := claims["picture"].(string)

	return FirebaseIdentity{UID: uid, Email: email, Name: name, Picture: picture}, nil
}

// publicKeys returns Google's current public keys, refetching at most once
// an hour.
func (v *FirebaseVerifier) publicKeys(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.keys != nil && time.Since(v.fetchedAt) < time.Hour {
		return v.keys, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleCertsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var certs map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&certs); err != nil {
		return nil, fmt.Errorf("decoding certs response: %w", err)
	}

	keys, err := parsePublicKeys(certs)
	if err != nil {
		return nil, err
	}

	v.keys = keys
	v.fetchedAt = time.Now()
	return keys, nil
}

func parsePublicKeys(certs map[string]string) (map[string]*rsa.PublicKey, error) {
	keys := make(map[string]*rsa.PublicKey, len(certs))
	for kid, pemStr := range certs {
		block, _ := pem.Decode([]byte(pemStr))
		if block == nil {
			return nil, fmt.Errorf("decoding pem for cert %q", kid)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parsing certificate %q: %w", kid, err)
		}
		pubKey, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("certificate %q public key is not RSA", kid)
		}
		keys[kid] = pubKey
	}
	return keys, nil
}
