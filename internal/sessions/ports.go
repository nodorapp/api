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

// SubscriptionSeeder gives a newly provisioned organization a starting
// subscription so entitlement checks never see one with zero subscription
// rows. Implemented by billing.Service.
type SubscriptionSeeder interface {
	SeedFreeSubscription(ctx context.Context, organizationID string) error
}

// EmailSender sends a brand-new user's welcome email (ADR-0012), on a
// best-effort basis — Login never fails because this does; see its own
// call site. Implemented directly by internal/platform/email.Client.
type EmailSender interface {
	Send(ctx context.Context, to, subject, htmlBody, textBody string) error
}

// UsageTracker records the new owner's own membership against the
// freshly provisioned organization's billing usage counters (ADR-0010) —
// tracking only, for now: a failure here never fails the login it's
// attached to (no enforcement is wired yet; see
// billing.Service.CheckEntitlement, still uncalled by any module). Has to
// run here, after SeedFreeSubscription: organizations.Service can't make
// this call itself despite owning the membership insert, since it's
// already one of billing.Service's own dependencies (ADR-0016) — the
// reverse dependency would be circular. Implemented by billing.Service.
type UsageTracker interface {
	IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error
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
	FindOrCreateUserByFirebaseUID(ctx context.Context, firebaseUID, email, displayName, avatarURL string) (userID string, wasCreated bool, err error)

	CreateSession(ctx context.Context, s NewSession) (Session, error)
	FindActiveSessionByRefreshHash(ctx context.Context, refreshHash string) (Session, error)
	RotateSession(ctx context.Context, sessionID, newRefreshHash string) error
	RevokeSession(ctx context.Context, sessionID string) error
	FindSessionByID(ctx context.Context, sessionID string) (Session, error)
	ListActiveSessionsByUser(ctx context.Context, userID string) ([]Session, error)

	UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error
	DeleteDevicePushToken(ctx context.Context, userID, deviceID string) error
}
