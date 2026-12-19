package organizations

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// inviteTTL is how long an invite stays redeemable. No ADR or plan.md
// entry sets this; seven days is a reasonable default for an invite link,
// matching the shape of common systems' own invite TTLs.
const inviteTTL = 7 * 24 * time.Hour

// Service is the organizations module's domain core (ADR-0016): creating
// and managing organizations, their memberships, invites, and the
// platform's own admin list. It depends only on Repository and
// PermissionChecker, never on a concrete adapter.
type Service struct {
	repo          Repository
	permissions   PermissionChecker
	email         EmailSender
	webBaseURL    string
	subscriptions SubscriptionSeeder
	usage         UsageTracker
	sessions      SessionRevoker
}

// accountDeletionGracePeriod is how long a soft-deleted account can be
// reactivated by simply logging back in (ADR-0042) — this project's own
// default, not a figure any statute sets; see the ADR for why 30 days.
const accountDeletionGracePeriod = 30 * 24 * time.Hour

func NewService(repo Repository, permissions PermissionChecker, email EmailSender, webBaseURL string) *Service {
	return &Service{repo: repo, permissions: permissions, email: email, webBaseURL: webBaseURL}
}

// SetSubscriptionSeeder wires in billing.Service after both services are
// constructed — see SubscriptionSeeder's own doc comment for why this
// can't be a NewService parameter like this module's other
// dependencies.
func (s *Service) SetSubscriptionSeeder(seeder SubscriptionSeeder) {
	s.subscriptions = seeder
}

// SetUsageTracker wires in billing.Service the same way
// SetSubscriptionSeeder does — see UsageTracker's own doc comment.
func (s *Service) SetUsageTracker(tracker UsageTracker) {
	s.usage = tracker
}

// SetSessionRevoker wires in sessions.Service the same way
// SetSubscriptionSeeder/SetUsageTracker do — see SessionRevoker's own
// doc comment.
func (s *Service) SetSessionRevoker(revoker SessionRevoker) {
	s.sessions = revoker
}

// trackMembershipUsage records delta against organizationID's "user"
// counter. Tracking only (see UsageTracker) — a failure is swallowed,
// never propagated, so a billing-side hiccup can never fail the
// membership change it's attached to.
func (s *Service) trackMembershipUsage(ctx context.Context, organizationID string, delta int) {
	_ = s.usage.IncrementUsage(ctx, organizationID, "user", delta)
}

// CreateOrganization creates a new organization and makes its creator the
// owner (the system "owner" role, ADR-0025) — every organization is
// created with exactly one owner, never zero. Every organization, first
// or fifth, also gets a free subscription row right away: billing and
// entitlement checks are keyed by organization_id and fail outright for
// one with zero subscription rows, and a user is free to own more than
// one organization (each independently on its own plan) via this same
// path, not only the one Login provisions for a brand-new account. The
// owner's own membership is counted against the new org's "user" usage
// too, for the same reason — see trackMembershipUsage, and AcceptInvite
// / RemoveMember for every other membership change that counts the
// same way.
func (s *Service) CreateOrganization(ctx context.Context, creatorUserID, name, taxID string) (Organization, error) {
	org, err := s.repo.CreateOrganizationWithOwner(ctx, creatorUserID, name, taxID)
	if err != nil {
		return Organization{}, err
	}
	if err := s.subscriptions.SeedFreeSubscription(ctx, org.ID); err != nil {
		return Organization{}, fmt.Errorf("seeding free subscription: %w", err)
	}
	s.trackMembershipUsage(ctx, org.ID, 1)
	return org, nil
}

// ProvisionDefaultOrganization creates a brand-new user's very first
// organization and lands them on it in one step (sessions.Service.Login,
// on first-ever login) — this module's own CreateOrganization (which
// already seeds the subscription, see its own doc comment) plus
// SetCurrentOrganization, composed for that one caller.
func (s *Service) ProvisionDefaultOrganization(ctx context.Context, userID, organizationName string) (organizationID string, err error) {
	org, err := s.CreateOrganization(ctx, userID, organizationName, "")
	if err != nil {
		return "", err
	}
	if err := s.repo.SetCurrentOrganization(ctx, userID, org.ID); err != nil {
		return "", fmt.Errorf("setting current organization: %w", err)
	}
	return org.ID, nil
}

func (s *Service) GetOrganization(ctx context.Context, userID, organizationID string) (Organization, error) {
	if _, err := s.repo.FindMembership(ctx, organizationID, userID); err != nil {
		return Organization{}, err
	}
	return s.repo.FindOrganizationByID(ctx, organizationID)
}

func (s *Service) ListMyOrganizations(ctx context.Context, userID string) ([]Organization, error) {
	return s.repo.ListOrganizationsByUser(ctx, userID)
}

// IsOrgMember reports whether userID has a membership row for
// organizationID, mirroring projects.Service.IsProjectMember: a
// membership-only read gate other modules (checklists) need, distinct
// from CheckOrgPermission's specific permission check.
func (s *Service) IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error) {
	_, err := s.repo.FindMembership(ctx, organizationID, userID)
	if err != nil {
		if errors.Is(err, ErrNotAMember) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// FindOwnerUserID returns organizationID's owner — see
// Repository.FindOwnerUserID.
func (s *Service) FindOwnerUserID(ctx context.Context, organizationID string) (string, error) {
	return s.repo.FindOwnerUserID(ctx, organizationID)
}

// FindUserEmail resolves a user id to its email, with no membership or
// permission check of its own — same shape as FindOwnerUserID, used by
// system-driven flows with no acting end-user (billing's Stripe webhook
// handler, resolving who a purchase-receipt email goes to).
func (s *Service) FindUserEmail(ctx context.Context, userID string) (string, error) {
	profile, err := s.repo.FindUserProfile(ctx, userID)
	if err != nil {
		return "", err
	}
	return profile.Email, nil
}

func (s *Service) UpdateOrganization(ctx context.Context, userID, organizationID, name, taxID string, settings []byte) (Organization, error) {
	if err := s.requirePermission(ctx, userID, organizationID, "organization.update"); err != nil {
		return Organization{}, err
	}
	return s.repo.UpdateOrganization(ctx, organizationID, name, taxID, settings)
}

func (s *Service) DeleteOrganization(ctx context.Context, userID, organizationID string) error {
	if err := s.requirePermission(ctx, userID, organizationID, "organization.delete"); err != nil {
		return err
	}
	return s.repo.SoftDeleteOrganization(ctx, organizationID)
}

func (s *Service) ListMembers(ctx context.Context, userID, organizationID string) ([]Membership, error) {
	if _, err := s.repo.FindMembership(ctx, organizationID, userID); err != nil {
		return nil, err
	}
	return s.repo.ListMemberships(ctx, organizationID)
}

// UpdateMemberRole changes a member's role. Reuses 'member.invite' as the
// gating permission: there's no separate catalog entry for "change an
// existing member's role" (ADR-0025's seed catalog doesn't have one), and
// whoever can invite a member with a given role can reasonably also
// reassign that role afterward.
func (s *Service) UpdateMemberRole(ctx context.Context, actingUserID, organizationID, targetUserID, roleID string) error {
	if err := s.requirePermission(ctx, actingUserID, organizationID, "member.invite"); err != nil {
		return err
	}
	return s.repo.UpdateMembershipRole(ctx, organizationID, targetUserID, roleID)
}

func (s *Service) RemoveMember(ctx context.Context, actingUserID, organizationID, targetUserID string) error {
	if err := s.requirePermission(ctx, actingUserID, organizationID, "member.remove"); err != nil {
		return err
	}

	target, err := s.repo.FindMembership(ctx, organizationID, targetUserID)
	if err != nil {
		return err
	}
	if target.IsOwner {
		return ErrCannotRemoveOwner
	}

	if err := s.repo.DeleteMembership(ctx, organizationID, targetUserID); err != nil {
		return err
	}
	s.trackMembershipUsage(ctx, organizationID, -1)

	// Best-effort: the removal itself already succeeded, and this is
	// just tidy-up. A removed member's own current_organization_id
	// (ADR-0037) must never keep pointing at an organization they can
	// no longer see — every org-scoped request the web/mobile client
	// makes against it next would just fail, with no page telling them
	// why. Land them back on an organization they still belong to
	// instead (every user owns at least one from signup, so this is
	// never actually empty in practice).
	if profile, err := s.repo.FindUserProfile(ctx, targetUserID); err == nil && profile.CurrentOrganizationID == organizationID {
		if remaining, err := s.repo.ListOrganizationsByUser(ctx, targetUserID); err == nil && len(remaining) > 0 {
			_ = s.repo.SetCurrentOrganization(ctx, targetUserID, remaining[0].ID)
		}
	}
	return nil
}

// FindSystemRoleID resolves a seeded system role's id by scope and name
// (e.g. "organization"/"member"), so a request can name a role by its
// well-known name instead of a client having to already know its UUID.
// Not permission-gated: the system role list is identical for every
// organization, so it carries no information worth protecting.
func (s *Service) FindSystemRoleID(ctx context.Context, scope, name string) (string, error) {
	return s.repo.FindSystemRoleID(ctx, scope, name)
}

func (s *Service) GetMyProfile(ctx context.Context, userID string) (UserProfile, error) {
	profile, err := s.repo.FindUserProfile(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return UserProfile{}, fmt.Errorf("checking platform admin status: %w", err)
	}
	profile.IsPlatformAdmin = isAdmin
	return profile, nil
}

// UpdateMyProfile updates the caller's own profile, including
// current_organization_id — purely session-landing convenience (ADR-0037),
// never consulted for authorization, which every request still does
// per-call against the organization/project id named explicitly in its
// path. Still checked for membership here (same idiom as GetOrganization)
// so a landing value can't be set to an organization the caller doesn't
// actually belong to — not a security gap either way, since nothing reads
// this field to authorize anything, but there's no reason to let it hold
// garbage.
func (s *Service) UpdateMyProfile(ctx context.Context, userID, displayName, phone, avatarURL, currentOrganizationID, timezone string) (UserProfile, error) {
	if currentOrganizationID != "" {
		if _, err := s.repo.FindMembership(ctx, currentOrganizationID, userID); err != nil {
			return UserProfile{}, err
		}
	}
	return s.repo.UpdateUserProfile(ctx, userID, displayName, phone, avatarURL, currentOrganizationID, timezone)
}

// DeleteMyAccount starts ADR-0042's account-deletion flow: it checks
// the ownership precondition, then soft-deletes the caller's own user
// row and revokes every session they have, on every device. It does
// not touch memberships, organizations, or platform-admin status —
// that's deferred to PurgeExpiredDeletedAccounts, specifically so that
// signing back in within the grace period (sessions.Repository.
// FindOrCreateUserByFirebaseUID clearing deleted_at) is a complete,
// clean undo rather than a partial one.
//
// No permission check: this acts on the caller's own account only,
// gated by nothing but being authenticated — there's no scope to check
// a permission against.
func (s *Service) DeleteMyAccount(ctx context.Context, userID string) error {
	orgs, err := s.repo.ListOrganizationsByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("listing organizations: %w", err)
	}

	var blocking []BlockingOrganization
	for _, org := range orgs {
		membership, err := s.repo.FindMembership(ctx, org.ID, userID)
		if err != nil {
			return fmt.Errorf("finding membership in %s: %w", org.ID, err)
		}
		if !membership.IsOwner {
			continue
		}
		members, err := s.repo.ListMemberships(ctx, org.ID)
		if err != nil {
			return fmt.Errorf("listing members of %s: %w", org.ID, err)
		}
		if len(members) > 1 {
			blocking = append(blocking, BlockingOrganization{OrganizationID: org.ID, Name: org.Name})
		}
	}
	if len(blocking) > 0 {
		return &AccountDeletionBlockedError{Organizations: blocking}
	}

	// Mirrors RemovePlatformAdmin's own invariant: AddPlatformAdmin
	// itself requires being a platform admin already, so letting the
	// sole remaining one delete their account would leave the platform
	// with no way to ever add another — permanently, not just until
	// someone notices.
	isPlatformAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return fmt.Errorf("checking platform admin status: %w", err)
	}
	if isPlatformAdmin {
		count, err := s.repo.CountPlatformAdmins(ctx)
		if err != nil {
			return fmt.Errorf("counting platform admins: %w", err)
		}
		if count <= 1 {
			return ErrCannotRemoveLastPlatformAdmin
		}
	}

	if err := s.repo.SoftDeleteUser(ctx, userID); err != nil {
		return fmt.Errorf("soft-deleting account: %w", err)
	}
	if err := s.sessions.RevokeAllSessions(ctx, userID); err != nil {
		return fmt.Errorf("revoking sessions: %w", err)
	}
	return nil
}

// PurgeExpiredDeletedAccounts is the standalone sweep (cmd/purgeaccounts)
// that finishes what DeleteMyAccount deferred, for every account whose
// 30-day grace period (ADR-0042) has lapsed: organizations the user
// solely owned are soft-deleted, memberships in organizations they
// didn't own are removed, any platform-admin grant is dropped, and the
// user row itself is anonymized. One user's failure doesn't stop the
// rest of the sweep; every error is joined and returned together with
// how many were purged.
func (s *Service) PurgeExpiredDeletedAccounts(ctx context.Context) (purged int, err error) {
	userIDs, err := s.repo.ListUsersDeletedBefore(ctx, time.Now().Add(-accountDeletionGracePeriod))
	if err != nil {
		return 0, fmt.Errorf("listing expired deleted accounts: %w", err)
	}

	var errs []error
	for _, userID := range userIDs {
		if purgeErr := s.purgeOneAccount(ctx, userID); purgeErr != nil {
			errs = append(errs, fmt.Errorf("purging %s: %w", userID, purgeErr))
			continue
		}
		purged++
	}
	return purged, errors.Join(errs...)
}

func (s *Service) purgeOneAccount(ctx context.Context, userID string) error {
	orgs, err := s.repo.ListOrganizationsByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("listing organizations: %w", err)
	}
	for _, org := range orgs {
		membership, err := s.repo.FindMembership(ctx, org.ID, userID)
		if err != nil {
			return fmt.Errorf("finding membership in %s: %w", org.ID, err)
		}
		if membership.IsOwner {
			if err := s.repo.SoftDeleteOrganization(ctx, org.ID); err != nil {
				return fmt.Errorf("soft-deleting solely-owned organization %s: %w", org.ID, err)
			}
			continue
		}
		if err := s.repo.DeleteMembership(ctx, org.ID, userID); err != nil {
			return fmt.Errorf("removing membership in %s: %w", org.ID, err)
		}
		// Mirrors RemoveMember's own bookkeeping — otherwise a purged
		// non-owner membership permanently overcounts that
		// organization's "user" usage, the same bug RemoveMember's own
		// tracking call exists to avoid.
		s.trackMembershipUsage(ctx, org.ID, -1)
	}

	// Harmless no-op if the user never was a platform admin (plain
	// DELETE). DeleteMyAccount already refuses to reach this point for
	// the sole remaining admin, so this only ever drops a grant that
	// had at least one other admin still standing.
	if err := s.repo.RemovePlatformAdmin(ctx, userID); err != nil {
		return fmt.Errorf("removing platform admin grant: %w", err)
	}

	if err := s.repo.AnonymizeUser(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing user: %w", err)
	}
	return nil
}

// CreateInvite requires 'member.invite'. The token is a high-entropy
// opaque value, like the sessions module's refresh token — unlike that
// token, it isn't hashed before storage, because an invite is looked up
// by the token itself (there's no separate "login" step that only ever
// needs the hash) and it's single-use/short-lived rather than a
// long-lived credential.
func (s *Service) CreateInvite(ctx context.Context, actingUserID, organizationID, email, roleID string, projectScopes []ProjectScope) (Invite, error) {
	if err := s.requirePermission(ctx, actingUserID, organizationID, "member.invite"); err != nil {
		return Invite{}, err
	}

	token, err := newInviteToken()
	if err != nil {
		return Invite{}, fmt.Errorf("generating invite token: %w", err)
	}

	invite, err := s.repo.CreateInvite(ctx, Invite{
		OrganizationID: organizationID,
		Email:          email,
		RoleID:         roleID,
		ProjectScopes:  projectScopes,
		SenderID:       actingUserID,
		Token:          token,
		ExpiresAt:      time.Now().Add(inviteTTL),
	})
	if err != nil {
		return Invite{}, err
	}

	// Best-effort, same reasoning as sessions.Service's welcome email: a
	// failed/unconfigured send must never fail the invite that was
	// already created and is usable by sharing its link manually.
	if org, orgErr := s.repo.FindOrganizationByID(ctx, organizationID); orgErr == nil {
		acceptURL := fmt.Sprintf("%s/invite?token=%s", s.webBaseURL, token)
		_ = s.email.Send(ctx, email, inviteEmailSubject(org.Name), inviteEmailHTML(org.Name, acceptURL), inviteEmailText(org.Name, acceptURL))
	}

	return invite, nil
}

func (s *Service) ListPendingInvites(ctx context.Context, actingUserID, organizationID string) ([]Invite, error) {
	if err := s.requirePermission(ctx, actingUserID, organizationID, "member.invite"); err != nil {
		return nil, err
	}
	return s.repo.ListPendingInvites(ctx, organizationID)
}

func (s *Service) RevokeInvite(ctx context.Context, actingUserID, organizationID, inviteID string) error {
	if err := s.requirePermission(ctx, actingUserID, organizationID, "member.invite"); err != nil {
		return err
	}
	return s.repo.DeleteInvite(ctx, organizationID, inviteID)
}

// AcceptInvite redeems an invite for the already-authenticated user who
// presents it. The user's account itself was already created-or-found by
// POST /auth/login (ADR-0029) before this is ever called — register vs.
// already-registered is handled entirely by that earlier login step, not
// here; this only has to confirm the invite was actually addressed to
// this account, via its email.
// AcceptInvite returns the organization the invite was for, so the caller
// (the HTTP handler, for the web console's invite-accept page) can land
// the user on it directly — AddOrgMembership alone doesn't change
// current_organization_id (ADR-0037's own field), so without this the
// web client would have no way to know which organization to switch to.
func (s *Service) AcceptInvite(ctx context.Context, userID, userEmail, token string) (Organization, error) {
	invite, err := s.repo.FindInviteByToken(ctx, token)
	if err != nil {
		return Organization{}, err
	}
	if invite.AcceptedAt != nil {
		return Organization{}, ErrInviteAlreadyAccepted
	}
	if time.Now().After(invite.ExpiresAt) {
		return Organization{}, ErrInviteExpired
	}
	if !strings.EqualFold(invite.Email, userEmail) {
		return Organization{}, ErrInviteEmailMismatch
	}

	if _, err := s.repo.FindMembership(ctx, invite.OrganizationID, userID); err == nil {
		return Organization{}, ErrAlreadyMember
	}

	if err := s.repo.AddOrgMembership(ctx, invite.OrganizationID, userID, invite.RoleID, invite.SenderID); err != nil {
		return Organization{}, fmt.Errorf("adding org membership: %w", err)
	}
	s.trackMembershipUsage(ctx, invite.OrganizationID, 1)

	for _, scope := range invite.ProjectScopes {
		if err := s.repo.AddProjectMembership(ctx, scope.ProjectID, invite.OrganizationID, userID, scope.RoleID); err != nil {
			return Organization{}, fmt.Errorf("adding project membership for project %s: %w", scope.ProjectID, err)
		}
	}

	if err := s.repo.MarkInviteAccepted(ctx, invite.ID); err != nil {
		return Organization{}, err
	}
	return s.repo.FindOrganizationByID(ctx, invite.OrganizationID)
}

func (s *Service) ListPlatformAdmins(ctx context.Context, actingUserID string) ([]string, error) {
	if err := s.requirePlatformAdmin(ctx, actingUserID); err != nil {
		return nil, err
	}
	return s.repo.ListPlatformAdmins(ctx)
}

func (s *Service) AddPlatformAdmin(ctx context.Context, actingUserID, targetUserID string) error {
	if err := s.requirePlatformAdmin(ctx, actingUserID); err != nil {
		return err
	}
	return s.repo.AddPlatformAdmin(ctx, targetUserID)
}

// RemovePlatformAdmin protects the platform from ever being left without
// a superadmin, the same invariant ADR-0025 enforces for an organization's
// owner role.
func (s *Service) RemovePlatformAdmin(ctx context.Context, actingUserID, targetUserID string) error {
	if err := s.requirePlatformAdmin(ctx, actingUserID); err != nil {
		return err
	}

	count, err := s.repo.CountPlatformAdmins(ctx)
	if err != nil {
		return fmt.Errorf("counting platform admins: %w", err)
	}
	if count <= 1 {
		return ErrCannotRemoveLastPlatformAdmin
	}

	return s.repo.RemovePlatformAdmin(ctx, targetUserID)
}

func (s *Service) requirePermission(ctx context.Context, userID, organizationID, permissionKey string) error {
	allowed, err := s.permissions.CheckOrgPermission(ctx, userID, organizationID, permissionKey)
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}

func (s *Service) requirePlatformAdmin(ctx context.Context, userID string) error {
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return fmt.Errorf("checking platform admin status: %w", err)
	}
	if !isAdmin {
		return ErrNotPlatformAdmin
	}
	return nil
}

func newInviteToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
