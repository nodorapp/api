package organizations

import (
	"context"
	"time"
)

// PermissionChecker is the authorization entry point this module calls
// before any mutating operation. Implemented by rbac.Service; declared
// here, not imported from internal/rbac, to keep this module decoupled
// from rbac's concrete adapter (ADR-0016).
type PermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// EmailSender sends an invitation email (ADR-0012) once CreateInvite has
// made the invite row. Implemented directly by
// internal/platform/email.Client.
type EmailSender interface {
	Send(ctx context.Context, to, subject, htmlBody, textBody string) error
}

// SubscriptionSeeder gives a brand-new organization a starting
// subscription, so an org is never left in a state where billing and
// entitlement checks (both keyed by organization_id) find zero
// subscription rows and fail outright. Implemented by billing.Service.
//
// Wired in by cmd/api/main.go calling Service.SetSubscriptionSeeder
// after construction, not through NewService: billing.NewService
// already takes this module's own Service as its
// OrgPermissionChecker/OrgMembershipChecker, so by the time this
// Service exists, billing.Service doesn't yet — a constructor
// parameter here would be a genuine cycle, not just a layering
// preference.
type SubscriptionSeeder interface {
	SeedFreeSubscription(ctx context.Context, organizationID string) error
}

// UsageTracker records an organization's own membership count against
// its billing usage counters (ADR-0010) — tracking only: a failure here
// never fails the membership change it's attached to (no enforcement is
// wired yet; see billing.Service.CheckEntitlement, still uncalled by any
// module). Implemented by billing.Service, wired the same way as
// SubscriptionSeeder (Service.SetUsageTracker after construction, for
// the same circular-dependency reason — see that port's own comment).
type UsageTracker interface {
	IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error
}

// SessionRevoker logs a deleted account out everywhere in one step
// (ADR-0042). Implemented by sessions.Service, wired the same way as
// SubscriptionSeeder/UsageTracker (Service.SetSessionRevoker after
// construction): sessions already depends on this module (for
// ProvisionDefaultOrganization), so a constructor parameter here would
// be a genuine cycle.
type SessionRevoker interface {
	RevokeAllSessions(ctx context.Context, userID string) error
}

// Repository persists organizations, memberships, user profiles, invites,
// and platform admins. Implemented by internal/organizations/postgres.
type Repository interface {
	CreateOrganizationWithOwner(ctx context.Context, ownerUserID, name, taxID string) (Organization, error)
	FindOrganizationByID(ctx context.Context, organizationID string) (Organization, error)
	UpdateOrganization(ctx context.Context, organizationID, name, taxID string, settings []byte) (Organization, error)
	SoftDeleteOrganization(ctx context.Context, organizationID string) error
	ListOrganizationsByUser(ctx context.Context, userID string) ([]Organization, error)

	FindMembership(ctx context.Context, organizationID, userID string) (Membership, error)
	ListMemberships(ctx context.Context, organizationID string) ([]Membership, error)
	UpdateMembershipRole(ctx context.Context, organizationID, userID, roleID string) error
	DeleteMembership(ctx context.Context, organizationID, userID string) error

	FindUserProfile(ctx context.Context, userID string) (UserProfile, error)
	UpdateUserProfile(ctx context.Context, userID, displayName, phone, avatarURL, currentOrganizationID, timezone string) (UserProfile, error)

	// SoftDeleteUser sets deleted_at (ADR-0042's account-deletion grace
	// period) — nothing else about the row changes; memberships and
	// solely-owned organizations are left untouched until
	// AnonymizeUser's own purge step, so a reactivating login (cleared
	// by sessions.Repository.FindOrCreateUserByFirebaseUID) restores
	// everything exactly as it was.
	SoftDeleteUser(ctx context.Context, userID string) error

	// AnonymizeUser is the purge sweep's terminal step once the grace
	// period has lapsed: it scrubs display_name/phone/avatar_url/email,
	// clears firebase_uid (freeing the identity for reuse by a new
	// account), and sets anonymized_at. The row and its id survive, so
	// billing/usage history that references it keeps working.
	AnonymizeUser(ctx context.Context, userID string) error

	// ListUsersDeletedBefore returns the ids of every user whose
	// deleted_at is set and at or before cutoff, and who hasn't been
	// anonymized yet — the purge sweep's own worklist.
	ListUsersDeletedBefore(ctx context.Context, cutoff time.Time) ([]string, error)

	// SetCurrentOrganization sets current_organization_id alone — narrower
	// than UpdateUserProfile's full-profile overwrite, for system-driven
	// flows (ProvisionDefaultOrganization) that must not touch
	// display_name/phone/avatar_url.
	SetCurrentOrganization(ctx context.Context, userID, organizationID string) error

	// FindSystemRoleID looks up a system role's id by scope and name (e.g.
	// the organization-scoped "owner" role seeded by the schema
	// migration), so callers don't hardcode a role UUID.
	FindSystemRoleID(ctx context.Context, scope, name string) (string, error)

	// FindOwnerUserID returns the id of organizationID's owner (the
	// member whose role has is_owner=true) — an internal lookup with no
	// membership check of its own, used by system-driven flows with no
	// acting end-user to check a permission against (e.g. billing's
	// Stripe webhook handler attributing a recurring subscription
	// charge to someone).
	FindOwnerUserID(ctx context.Context, organizationID string) (string, error)

	CreateInvite(ctx context.Context, inv Invite) (Invite, error)
	FindInviteByToken(ctx context.Context, token string) (Invite, error)
	ListPendingInvites(ctx context.Context, organizationID string) ([]Invite, error)
	MarkInviteAccepted(ctx context.Context, inviteID string) error
	DeleteInvite(ctx context.Context, organizationID, inviteID string) error

	// AddOrgMembership and AddProjectMembership back AcceptInvite: joining
	// an organization, and optionally the projects named in
	// invites.project_scopes, in one accept call.
	AddOrgMembership(ctx context.Context, organizationID, userID, roleID, invitedBy string) error
	AddProjectMembership(ctx context.Context, projectID, organizationID, userID, roleID string) error

	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
	ListPlatformAdmins(ctx context.Context) ([]string, error)
	AddPlatformAdmin(ctx context.Context, userID string) error
	RemovePlatformAdmin(ctx context.Context, userID string) error
	CountPlatformAdmins(ctx context.Context) (int, error)
}
