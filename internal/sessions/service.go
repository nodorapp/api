package sessions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// Service is the sessions module's domain core (ADR-0016): it exchanges a
// Firebase ID token for the backend's own session (ADR-0029), rotates that
// session's refresh token, and manages per-device sessions and push tokens
// (ADR-0022). It depends only on the ports above, never on a concrete
// adapter, so it can be tested against fakes instead of real Postgres,
// Firebase, or the JWT signer.
type Service struct {
	repo          Repository
	firebase      FirebaseVerifier
	tokens        AccessTokenIssuer
	organizations OrganizationProvisioner
	email         EmailSender
	webBaseURL    string
}

func NewService(repo Repository, firebase FirebaseVerifier, tokens AccessTokenIssuer, organizations OrganizationProvisioner, email EmailSender, webBaseURL string) *Service {
	return &Service{
		repo: repo, firebase: firebase, tokens: tokens,
		organizations: organizations, email: email,
		webBaseURL: webBaseURL,
	}
}

// Login exchanges a Firebase ID token for the backend's own access token
// and a new per-device session (ADR-0029). Logging in on a new device never
// invalidates existing sessions (ADR-0022); logging in again on the same
// device refreshes that device's existing session row instead of failing on
// the sessions table's (user_id, device_id) uniqueness.
func (s *Service) Login(ctx context.Context, idToken, deviceID, deviceName, platform, ipAddress string) (LoginResult, error) {
	identity, err := s.firebase.Verify(ctx, idToken)
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: %v", ErrInvalidFirebaseToken, err)
	}

	displayName := identity.Name
	if displayName == "" {
		displayName = identity.Email
	}

	userID, wasCreated, wasReactivated, err := s.repo.FindOrCreateUserByFirebaseUID(ctx, identity.UID, identity.Email, displayName, identity.Picture)
	if err != nil {
		return LoginResult{}, fmt.Errorf("finding or creating user: %w", err)
	}

	// First-ever login for this account: there is no other path to an
	// organization in the mobile client today (no "create organization"
	// or "accept invite" UI), so without this a new user would sign up
	// straight into a permanently disabled Home screen.
	if wasCreated {
		// Seeds its own free subscription and the owner's own "user"
		// usage counter too now (organizations.Service.CreateOrganization
		// and trackMembershipUsage's own doc comments) — no separate
		// calls here for either.
		if _, err := s.organizations.ProvisionDefaultOrganization(ctx, userID, displayName+"'s organization"); err != nil {
			return LoginResult{}, fmt.Errorf("provisioning default organization: %w", err)
		}

		// Best-effort: a failed/unconfigured send must never fail the
		// login that just created the account.
		_ = s.email.Send(ctx, identity.Email, welcomeEmailSubject, welcomeEmailHTML(displayName, s.webBaseURL), welcomeEmailText(displayName, s.webBaseURL))
	}

	refreshToken, refreshHash, err := newRefreshToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generating refresh token: %w", err)
	}

	if _, err := s.repo.CreateSession(ctx, NewSession{
		UserID:           userID,
		DeviceID:         deviceID,
		DeviceName:       deviceName,
		Platform:         platform,
		RefreshTokenHash: refreshHash,
		IPAddress:        ipAddress,
	}); err != nil {
		return LoginResult{}, fmt.Errorf("creating session: %w", err)
	}

	accessToken, err := s.tokens.Issue(userID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("issuing access token: %w", err)
	}

	return LoginResult{AccessToken: accessToken, RefreshToken: refreshToken, AccountReactivated: wasReactivated}, nil
}

// Refresh rotates a session's refresh token and issues a new access token.
// The presented refresh token stops working the instant this succeeds — the
// client is expected to persist the newest one, not retry with a stale one.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (LoginResult, error) {
	session, err := s.repo.FindActiveSessionByRefreshHash(ctx, hashRefreshToken(refreshToken))
	if err != nil {
		return LoginResult{}, fmt.Errorf("%w: %v", ErrInvalidRefreshToken, err)
	}

	newToken, newHash, err := newRefreshToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("generating refresh token: %w", err)
	}

	if err := s.repo.RotateSession(ctx, session.ID, newHash); err != nil {
		return LoginResult{}, fmt.Errorf("rotating session: %w", err)
	}

	accessToken, err := s.tokens.Issue(session.UserID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("issuing access token: %w", err)
	}

	return LoginResult{AccessToken: accessToken, RefreshToken: newToken}, nil
}

// ListSessions lists a user's active sessions (the "active sessions" screen
// from ADR-0022).
func (s *Service) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	return s.repo.ListActiveSessionsByUser(ctx, userID)
}

// RevokeSession logs a specific device out: it revokes that device's
// refresh token and deletes its push-token record (ADR-0022), without
// touching the user's other sessions.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	session, err := s.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSessionNotFound, err)
	}
	if session.UserID != userID {
		return ErrForbidden
	}

	if err := s.repo.RevokeSession(ctx, sessionID); err != nil {
		return fmt.Errorf("revoking session: %w", err)
	}

	if err := s.repo.DeleteDevicePushToken(ctx, userID, session.DeviceID); err != nil {
		return fmt.Errorf("deleting device push token: %w", err)
	}

	return nil
}

// RevokeAllSessions implements the SessionRevoker port organizations.
// Service calls on account deletion (ADR-0042) — no caller/ownership
// check of its own, since it's never reachable from an HTTP route
// directly, only from that one trusted internal call site.
func (s *Service) RevokeAllSessions(ctx context.Context, userID string) error {
	return s.repo.RevokeAllSessions(ctx, userID)
}

// UpsertDevicePushToken registers or updates the FCM token for a device.
// Upserted by (user_id, device_id): logging in on a new device never
// overwrites another device's push token (ADR-0022).
func (s *Service) UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error {
	return s.repo.UpsertDevicePushToken(ctx, userID, deviceID, fcmToken)
}

// newRefreshToken generates a high-entropy opaque token (so SHA-256 hashing
// is adequate here, unlike for a user-chosen password) and its hash. Only
// the hash is ever persisted (ADR-0019).
func newRefreshToken() (raw, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("reading random bytes: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashRefreshToken(raw), nil
}

func hashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
