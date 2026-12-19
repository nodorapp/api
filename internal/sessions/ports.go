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

// OrganizationProvisioner creates a brand-new user's starting
// organization and lands them on it, so signing up and having a working
// organization happen together — there is no other path to one in the
// mobile client today (no "create organization" or "accept invite" UI;
// see plan.md's Fase 8 polish gap). Implemented by organizations.Service.
type OrganizationProvisioner interface {
	// ProvisionDefaultOrganization creates organizationName owned by
	// userID and sets it as that user's current_organization_id (ADR-0037)
	// in one step, returning its id.
	ProvisionDefaultOrganization(ctx context.Context, userID, organizationName string) (organizationID string, err error)
}

// EmailSender sends a brand-new user's welcome email (ADR-0012), on a
// best-effort basis — Login never fails because this does; see its own
// call site. Implemented directly by internal/platform/email.Client.
type EmailSender interface {
	Send(ctx context.Context, to, subject, htmlBody, textBody string) error
}

// Repository persists sessions, device push tokens, and the minimal user
// record a session is attached to. Implemented by internal/sessions/postgres.
type Repository interface {
	// FindOrCreateUserByFirebaseUID returns the internal user id for a
	// Firebase UID, creating a minimal users row on first login (wasCreated
	// reports which it did, so Login knows whether to provision a starting
	// organization). Full user profile management (beyond this bootstrap
	// row) belongs to the organizations module (Phase 3) — this only
	// creates enough of a user to attach a session to.
	//
	// wasReactivated reports whether the matched row had deleted_at set
	// (ADR-0042's account-deletion grace period) — this call always
	// clears deleted_at unconditionally on a match, so any successful
	// login within the grace period cancels a pending deletion, with no
	// separate "undelete" step. It's false whenever wasCreated is true:
	// there's nothing to reactivate for a brand-new row.
	FindOrCreateUserByFirebaseUID(ctx context.Context, firebaseUID, email, displayName, avatarURL string) (userID string, wasCreated, wasReactivated bool, err error)

	CreateSession(ctx context.Context, s NewSession) (Session, error)
	FindActiveSessionByRefreshHash(ctx context.Context, refreshHash string) (Session, error)
	RotateSession(ctx context.Context, sessionID, newRefreshHash string) error
	RevokeSession(ctx context.Context, sessionID string) error

	// RevokeAllSessions revokes every session userID has, on every
	// device — account deletion's one-step logout-everywhere (ADR-0042).
	RevokeAllSessions(ctx context.Context, userID string) error
	FindSessionByID(ctx context.Context, sessionID string) (Session, error)
	ListActiveSessionsByUser(ctx context.Context, userID string) ([]Session, error)

	UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error
	DeleteDevicePushToken(ctx context.Context, userID, deviceID string) error
}
