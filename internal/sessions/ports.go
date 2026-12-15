package sessions

import "context"

// FirebaseVerifier verifies a Firebase ID token and returns the identity it
// carries. Implemented by internal/platform/auth.FirebaseVerifier.
type FirebaseVerifier interface {
	Verify(ctx context.Context, idToken string) (FirebaseIdentity, error)
}

// AccessTokenIssuer mints the backend's own access JWT (ADR-0019, ADR-0029).
// Implemented by internal/platform/auth.AccessTokenIssuer.
type AccessTokenIssuer interface {
	Issue(userID string) (string, error)
}

// Repository persists sessions, device push tokens, and the minimal user
// record a session is attached to. Implemented by internal/sessions/postgres.
type Repository interface {
	// FindOrCreateUserByFirebaseUID returns the internal user id for a
	// Firebase UID, creating a minimal users row on first login. Full user
	// profile management (beyond this bootstrap row) belongs to the
	// organizations module (Phase 3) — this only creates enough of a user
	// to attach a session to.
	FindOrCreateUserByFirebaseUID(ctx context.Context, firebaseUID, email, displayName, avatarURL string) (userID string, err error)

	CreateSession(ctx context.Context, s NewSession) (Session, error)
	FindActiveSessionByRefreshHash(ctx context.Context, refreshHash string) (Session, error)
	RotateSession(ctx context.Context, sessionID, newRefreshHash string) error
	RevokeSession(ctx context.Context, sessionID string) error
	FindSessionByID(ctx context.Context, sessionID string) (Session, error)
	ListActiveSessionsByUser(ctx context.Context, userID string) ([]Session, error)

	UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error
	DeleteDevicePushToken(ctx context.Context, userID, deviceID string) error
}
