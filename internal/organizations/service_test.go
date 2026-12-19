package organizations

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	orgs               map[string]Organization
	memberships        map[string]Membership // "orgID|userID" -> membership
	profiles           map[string]UserProfile
	invites            map[string]Invite // by token
	platformAdmins     map[string]bool
	systemRoleIDs      map[string]string    // "scope|name" -> role id
	projectMemberships []string             // "projectID|orgID|userID|roleID" log, for assertions
	deletedUsers       map[string]time.Time // userID -> deleted_at
	anonymizedUsers    map[string]bool
	nextSeq            int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		orgs:            map[string]Organization{},
		memberships:     map[string]Membership{},
		profiles:        map[string]UserProfile{},
		invites:         map[string]Invite{},
		platformAdmins:  map[string]bool{},
		systemRoleIDs:   map[string]string{"organization|owner": "role-owner", "organization|member": "role-member"},
		deletedUsers:    map[string]time.Time{},
		anonymizedUsers: map[string]bool{},
	}
}

func (f *fakeRepository) SoftDeleteUser(ctx context.Context, userID string) error {
	f.deletedUsers[userID] = time.Now()
	return nil
}

func (f *fakeRepository) AnonymizeUser(ctx context.Context, userID string) error {
	f.anonymizedUsers[userID] = true
	return nil
}

func (f *fakeRepository) ListUsersDeletedBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	var ids []string
	for userID, deletedAt := range f.deletedUsers {
		if f.anonymizedUsers[userID] {
			continue
		}
		if !deletedAt.After(cutoff) {
			ids = append(ids, userID)
		}
	}
	return ids, nil
}

// fakeSessionRevoker is a stand-in for sessions.Service, wired the same
// way as fakeSubscriptionSeeder (SetSessionRevoker after construction).
type fakeSessionRevoker struct {
	revokedUserIDs []string
}

func (f *fakeSessionRevoker) RevokeAllSessions(ctx context.Context, userID string) error {
	f.revokedUserIDs = append(f.revokedUserIDs, userID)
	return nil
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) CreateOrganizationWithOwner(ctx context.Context, ownerUserID, name, taxID string) (Organization, error) {
	org := Organization{ID: f.nextID("org"), Name: name, TaxID: taxID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	f.orgs[org.ID] = org
	f.memberships[org.ID+"|"+ownerUserID] = Membership{
		ID: f.nextID("mem"), OrganizationID: org.ID, UserID: ownerUserID,
		RoleID: f.systemRoleIDs["organization|owner"], RoleName: "owner", IsOwner: true,
	}
	return org, nil
}

func (f *fakeRepository) FindOrganizationByID(ctx context.Context, organizationID string) (Organization, error) {
	o, ok := f.orgs[organizationID]
	if !ok {
		return Organization{}, ErrOrganizationNotFound
	}
	return o, nil
}

func (f *fakeRepository) UpdateOrganization(ctx context.Context, organizationID, name, taxID string, settings []byte) (Organization, error) {
	o, ok := f.orgs[organizationID]
	if !ok {
		return Organization{}, ErrOrganizationNotFound
	}
	o.Name, o.TaxID, o.Settings = name, taxID, settings
	f.orgs[organizationID] = o
	return o, nil
}

func (f *fakeRepository) SoftDeleteOrganization(ctx context.Context, organizationID string) error {
	if _, ok := f.orgs[organizationID]; !ok {
		return ErrOrganizationNotFound
	}
	delete(f.orgs, organizationID)
	return nil
}

func (f *fakeRepository) ListOrganizationsByUser(ctx context.Context, userID string) ([]Organization, error) {
	var out []Organization
	for key, m := range f.memberships {
		_ = key
		if m.UserID == userID {
			out = append(out, f.orgs[m.OrganizationID])
		}
	}
	return out, nil
}

func (f *fakeRepository) FindMembership(ctx context.Context, organizationID, userID string) (Membership, error) {
	m, ok := f.memberships[organizationID+"|"+userID]
	if !ok {
		return Membership{}, ErrNotAMember
	}
	return m, nil
}

func (f *fakeRepository) ListMemberships(ctx context.Context, organizationID string) ([]Membership, error) {
	var out []Membership
	for _, m := range f.memberships {
		if m.OrganizationID == organizationID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeRepository) UpdateMembershipRole(ctx context.Context, organizationID, userID, roleID string) error {
	m, ok := f.memberships[organizationID+"|"+userID]
	if !ok {
		return ErrMemberNotFound
	}
	m.RoleID = roleID
	m.IsOwner = roleID == f.systemRoleIDs["organization|owner"]
	f.memberships[organizationID+"|"+userID] = m
	return nil
}

func (f *fakeRepository) DeleteMembership(ctx context.Context, organizationID, userID string) error {
	key := organizationID + "|" + userID
	if _, ok := f.memberships[key]; !ok {
		return ErrMemberNotFound
	}
	delete(f.memberships, key)
	return nil
}

func (f *fakeRepository) FindUserProfile(ctx context.Context, userID string) (UserProfile, error) {
	p, ok := f.profiles[userID]
	if !ok {
		return UserProfile{ID: userID, Email: userID + "@example.com"}, nil
	}
	return p, nil
}

func (f *fakeRepository) UpdateUserProfile(ctx context.Context, userID, displayName, phone, avatarURL, currentOrganizationID, timezone string) (UserProfile, error) {
	p := UserProfile{
		ID:                    userID,
		Email:                 userID + "@example.com",
		DisplayName:           displayName,
		Phone:                 phone,
		AvatarURL:             avatarURL,
		CurrentOrganizationID: currentOrganizationID,
		Timezone:              timezone,
	}
	f.profiles[userID] = p
	return p, nil
}

func (f *fakeRepository) SetCurrentOrganization(ctx context.Context, userID, organizationID string) error {
	p := f.profiles[userID]
	p.ID = userID
	p.CurrentOrganizationID = organizationID
	f.profiles[userID] = p
	return nil
}

func (f *fakeRepository) FindSystemRoleID(ctx context.Context, scope, name string) (string, error) {
	id, ok := f.systemRoleIDs[scope+"|"+name]
	if !ok {
		return "", ErrSystemRoleNotFound
	}
	return id, nil
}

func (f *fakeRepository) FindOwnerUserID(ctx context.Context, organizationID string) (string, error) {
	for _, m := range f.memberships {
		if m.OrganizationID == organizationID && m.IsOwner {
			return m.UserID, nil
		}
	}
	return "", ErrOwnerNotFound
}

func (f *fakeRepository) CreateInvite(ctx context.Context, inv Invite) (Invite, error) {
	inv.ID = f.nextID("invite")
	inv.CreatedAt = time.Now()
	f.invites[inv.Token] = inv
	return inv, nil
}

func (f *fakeRepository) FindInviteByToken(ctx context.Context, token string) (Invite, error) {
	inv, ok := f.invites[token]
	if !ok {
		return Invite{}, ErrInviteNotFound
	}
	return inv, nil
}

func (f *fakeRepository) ListPendingInvites(ctx context.Context, organizationID string) ([]Invite, error) {
	var out []Invite
	for _, inv := range f.invites {
		if inv.OrganizationID == organizationID && inv.AcceptedAt == nil {
			out = append(out, inv)
		}
	}
	return out, nil
}

func (f *fakeRepository) MarkInviteAccepted(ctx context.Context, inviteID string) error {
	for token, inv := range f.invites {
		if inv.ID == inviteID {
			now := time.Now()
			inv.AcceptedAt = &now
			f.invites[token] = inv
			return nil
		}
	}
	return ErrInviteNotFound
}

func (f *fakeRepository) DeleteInvite(ctx context.Context, organizationID, inviteID string) error {
	for token, inv := range f.invites {
		if inv.ID == inviteID && inv.OrganizationID == organizationID {
			delete(f.invites, token)
			return nil
		}
	}
	return ErrInviteNotFound
}

func (f *fakeRepository) AddOrgMembership(ctx context.Context, organizationID, userID, roleID, invitedBy string) error {
	f.memberships[organizationID+"|"+userID] = Membership{
		ID: f.nextID("mem"), OrganizationID: organizationID, UserID: userID, RoleID: roleID, InvitedBy: invitedBy,
	}
	return nil
}

func (f *fakeRepository) AddProjectMembership(ctx context.Context, projectID, organizationID, userID, roleID string) error {
	f.projectMemberships = append(f.projectMemberships, fmt.Sprintf("%s|%s|%s|%s", projectID, organizationID, userID, roleID))
	return nil
}

func (f *fakeRepository) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.platformAdmins[userID], nil
}

func (f *fakeRepository) ListPlatformAdmins(ctx context.Context) ([]string, error) {
	var out []string
	for id, ok := range f.platformAdmins {
		if ok {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeRepository) AddPlatformAdmin(ctx context.Context, userID string) error {
	f.platformAdmins[userID] = true
	return nil
}

func (f *fakeRepository) RemovePlatformAdmin(ctx context.Context, userID string) error {
	delete(f.platformAdmins, userID)
	return nil
}

func (f *fakeRepository) CountPlatformAdmins(ctx context.Context) (int, error) {
	count := 0
	for _, ok := range f.platformAdmins {
		if ok {
			count++
		}
	}
	return count, nil
}

// fakePermissionChecker grants exactly the permissions listed, regardless
// of who asks — Service's own authorization logic (owner protection, last
// platform admin, email matching) is what these tests exercise, not
// rbac's own permission evaluation (covered by rbac/service_test.go).
type fakePermissionChecker struct {
	granted map[string]bool // "userID|orgID|key" -> true
}

func (f fakePermissionChecker) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+organizationID+"|"+permissionKey], nil
}

// fakeEmailSender records every send instead of delivering anything —
// enough for tests to assert an invite email was (or wasn't) sent,
// without a real EmailSender.
type fakeEmailSender struct {
	sent []sentEmail
}

type sentEmail struct {
	to, subject, htmlBody, textBody string
}

func (f *fakeEmailSender) Send(ctx context.Context, to, subject, htmlBody, textBody string) error {
	f.sent = append(f.sent, sentEmail{to: to, subject: subject, htmlBody: htmlBody, textBody: textBody})
	return nil
}

// fakeSubscriptionSeeder is a stand-in for billing.Service, wired in the
// same way main.go wires the real one (SetSubscriptionSeeder after
// construction, not through NewService — see that method's doc comment)
// so CreateOrganization's seeding call has something to call. err, if
// set, lets a test simulate a seeding failure.
type fakeSubscriptionSeeder struct {
	seededOrganizationIDs []string
	err                   error
}

func (f *fakeSubscriptionSeeder) SeedFreeSubscription(ctx context.Context, organizationID string) error {
	if f.err != nil {
		return f.err
	}
	f.seededOrganizationIDs = append(f.seededOrganizationIDs, organizationID)
	return nil
}

// fakeUsageTracker is a stand-in for billing.Service, wired the same way
// as fakeSubscriptionSeeder (SetUsageTracker after construction).
type fakeUsageTracker struct {
	deltas map[string]int // "organizationID|assetType" -> running total
}

func (f *fakeUsageTracker) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	if f.deltas == nil {
		f.deltas = map[string]int{}
	}
	f.deltas[organizationID+"|"+assetType] += delta
	return nil
}

// current_organization_id is session-landing convenience only (ADR-0037),
// never consulted for authorization — this just checks GetMyProfile and
// UpdateMyProfile round-trip it like any other profile field, given the
// caller actually belongs to the organization being set.
func TestService_UpdateMyProfile_RoundTripsCurrentOrganizationID(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, err := repo.CreateOrganizationWithOwner(context.Background(), "user-1", "Acme", "")
	if err != nil {
		t.Fatalf("CreateOrganizationWithOwner: %v", err)
	}

	updated, err := svc.UpdateMyProfile(context.Background(), "user-1", "Ray", "", "", org.ID, "")
	if err != nil {
		t.Fatalf("UpdateMyProfile: %v", err)
	}
	if updated.CurrentOrganizationID != org.ID {
		t.Errorf("CurrentOrganizationID = %q, want %q", updated.CurrentOrganizationID, org.ID)
	}

	fetched, err := svc.GetMyProfile(context.Background(), "user-1")
	if err != nil {
		t.Fatalf("GetMyProfile: %v", err)
	}
	if fetched.CurrentOrganizationID != org.ID {
		t.Errorf("GetMyProfile CurrentOrganizationID = %q, want %q", fetched.CurrentOrganizationID, org.ID)
	}
}

// Not a security boundary (ADR-0037 again — nothing authorizes against
// this field), but there's no reason to let it hold an organization id
// the caller has no membership row for.
func TestService_UpdateMyProfile_RejectsOrganizationCallerIsNotMemberOf(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, err := repo.CreateOrganizationWithOwner(context.Background(), "user-2", "Someone Else's Org", "")
	if err != nil {
		t.Fatalf("CreateOrganizationWithOwner: %v", err)
	}

	_, err = svc.UpdateMyProfile(context.Background(), "user-1", "Ray", "", "", org.ID, "")
	if !errors.Is(err, ErrNotAMember) {
		t.Fatalf("UpdateMyProfile error = %v, want ErrNotAMember", err)
	}
}

func TestService_CreateOrganization_CreatorBecomesOwner(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	subs := &fakeSubscriptionSeeder{}
	svc.SetSubscriptionSeeder(subs)
	usage := &fakeUsageTracker{}
	svc.SetUsageTracker(usage)

	org, err := svc.CreateOrganization(context.Background(), "user-1", "Acme", "")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}

	membership, err := repo.FindMembership(context.Background(), org.ID, "user-1")
	if err != nil {
		t.Fatalf("FindMembership: %v", err)
	}
	if !membership.IsOwner {
		t.Error("organization creator should hold the owner role")
	}
	if len(subs.seededOrganizationIDs) != 1 || subs.seededOrganizationIDs[0] != org.ID {
		t.Errorf("expected a free subscription seeded for %s, got %v", org.ID, subs.seededOrganizationIDs)
	}
	if got := usage.deltas[org.ID+"|user"]; got != 1 {
		t.Errorf("expected the creator's own membership tracked as %s|user += 1, got %d", org.ID, got)
	}
}

// A user creating a second (or fifth) organization must get a working
// one just like their first — this is what makes owning several
// organizations, each independently on its own plan, actually usable
// rather than leaving every org after the first with zero subscription
// rows (what billing's entitlement checks look up by organization_id).
func TestService_CreateOrganization_SeedsSubscriptionForEveryOrganization(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	subs := &fakeSubscriptionSeeder{}
	svc.SetSubscriptionSeeder(subs)
	usage := &fakeUsageTracker{}
	svc.SetUsageTracker(usage)

	first, err := svc.CreateOrganization(context.Background(), "user-1", "First Org", "")
	if err != nil {
		t.Fatalf("CreateOrganization (first): %v", err)
	}
	second, err := svc.CreateOrganization(context.Background(), "user-1", "Second Org", "")
	if err != nil {
		t.Fatalf("CreateOrganization (second): %v", err)
	}

	want := []string{first.ID, second.ID}
	if len(subs.seededOrganizationIDs) != 2 || subs.seededOrganizationIDs[0] != want[0] || subs.seededOrganizationIDs[1] != want[1] {
		t.Errorf("expected a free subscription seeded for each of %v, got %v", want, subs.seededOrganizationIDs)
	}
	if usage.deltas[first.ID+"|user"] != 1 || usage.deltas[second.ID+"|user"] != 1 {
		t.Errorf("expected each organization's own creator tracked independently, got %v", usage.deltas)
	}
}

func TestService_CreateOrganization_FailsIfSubscriptionSeedingFails(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	seedErr := errors.New("billing unavailable")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{err: seedErr})
	svc.SetUsageTracker(&fakeUsageTracker{})

	if _, err := svc.CreateOrganization(context.Background(), "user-1", "Acme", ""); !errors.Is(err, seedErr) {
		t.Fatalf("CreateOrganization error = %v, want wrapping %v", err, seedErr)
	}
}

func TestService_RemoveMember_ProtectsOwner(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{granted: map[string]bool{"admin-1|org-1|member.remove": true}}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")

	err := svc.RemoveMember(context.Background(), "admin-1", org.ID, "owner-1")
	if !errors.Is(err, ErrCannotRemoveOwner) {
		t.Fatalf("RemoveMember error = %v, want ErrCannotRemoveOwner", err)
	}
}

func TestService_RemoveMember_RequiresPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173") // nothing granted
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	repo.AddOrgMembership(context.Background(), org.ID, "member-1", "role-member", "owner-1")

	err := svc.RemoveMember(context.Background(), "no-permission-user", org.ID, "member-1")
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("RemoveMember error = %v, want ErrPermissionDenied", err)
	}
}

// A removed member must stop counting against the organization's "user"
// usage, the same way accepting an invite (TestService_AcceptInvite_
// Success) and creating the organization both counted them in —
// otherwise the counter only ever grows and eventually lies about how
// many seats are actually in use.
func TestService_RemoveMember_DecrementsUsage(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{granted: map[string]bool{"owner-1|org-1|member.remove": true}}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	usage := &fakeUsageTracker{}
	svc.SetUsageTracker(usage)

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	if err := repo.AddOrgMembership(context.Background(), org.ID, "member-1", "role-member", "owner-1"); err != nil {
		t.Fatalf("AddOrgMembership: %v", err)
	}
	usage.deltas[org.ID+"|user"] = 2 // owner (tracked by CreateOrganization) + member-1, seeded directly since AddOrgMembership here bypasses AcceptInvite's own tracking

	if err := svc.RemoveMember(context.Background(), "owner-1", org.ID, "member-1"); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if got := usage.deltas[org.ID+"|user"]; got != 1 {
		t.Errorf("expected %s|user back down to 1 after removal, got %d", org.ID, got)
	}
}

// TestService_DeleteMyAccount_BlocksOwnerOfMultiMemberOrganization
// exercises ADR-0042's precondition: deleting the account of the sole
// owner of an organization with other members is rejected, naming that
// organization, rather than silently orphaning it.
func TestService_DeleteMyAccount_BlocksOwnerOfMultiMemberOrganization(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	if err := repo.AddOrgMembership(context.Background(), org.ID, "member-1", "role-member", "owner-1"); err != nil {
		t.Fatalf("AddOrgMembership: %v", err)
	}

	err := svc.DeleteMyAccount(context.Background(), "owner-1")
	var blocked *AccountDeletionBlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("DeleteMyAccount error = %v, want *AccountDeletionBlockedError", err)
	}
	if len(blocked.Organizations) != 1 || blocked.Organizations[0].OrganizationID != org.ID {
		t.Errorf("blocked organizations = %+v, want just %s", blocked.Organizations, org.ID)
	}
	if _, deleted := repo.deletedUsers["owner-1"]; deleted {
		t.Error("account should not be soft-deleted when the precondition fails")
	}
}

// TestService_DeleteMyAccount_AllowsSoleOwnerOfSingleMemberOrganization
// is the other half of the same precondition: an organization where the
// deleting user is the only member has no one left to orphan, so it
// doesn't block.
func TestService_DeleteMyAccount_AllowsSoleOwnerOfSingleMemberOrganization(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	revoker := &fakeSessionRevoker{}
	svc.SetSessionRevoker(revoker)

	svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")

	if err := svc.DeleteMyAccount(context.Background(), "owner-1"); err != nil {
		t.Fatalf("DeleteMyAccount: %v", err)
	}
	if _, deleted := repo.deletedUsers["owner-1"]; !deleted {
		t.Error("account should be soft-deleted")
	}
	if len(revoker.revokedUserIDs) != 1 || revoker.revokedUserIDs[0] != "owner-1" {
		t.Errorf("revokedUserIDs = %v, want [\"owner-1\"]", revoker.revokedUserIDs)
	}
}

// TestService_DeleteMyAccount_BlocksSoleRemainingPlatformAdmin mirrors
// RemovePlatformAdmin's own invariant: AddPlatformAdmin itself requires
// being a platform admin already, so letting the last one delete their
// account would leave the platform with no way to ever add another.
func TestService_DeleteMyAccount_BlocksSoleRemainingPlatformAdmin(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	svc.CreateOrganization(context.Background(), "admin-1", "Acme", "")
	repo.platformAdmins["admin-1"] = true

	err := svc.DeleteMyAccount(context.Background(), "admin-1")
	if !errors.Is(err, ErrCannotRemoveLastPlatformAdmin) {
		t.Fatalf("DeleteMyAccount error = %v, want ErrCannotRemoveLastPlatformAdmin", err)
	}
	if _, deleted := repo.deletedUsers["admin-1"]; deleted {
		t.Error("account should not be soft-deleted when the last-admin precondition fails")
	}
}

// TestService_DeleteMyAccount_AllowsPlatformAdminWithAnotherAdminLeft is
// the other half: deleting isn't blocked just for being a platform
// admin, only for being the last one.
func TestService_DeleteMyAccount_AllowsPlatformAdminWithAnotherAdminLeft(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	svc.CreateOrganization(context.Background(), "admin-1", "Acme", "")
	repo.platformAdmins["admin-1"] = true
	repo.platformAdmins["admin-2"] = true

	if err := svc.DeleteMyAccount(context.Background(), "admin-1"); err != nil {
		t.Fatalf("DeleteMyAccount: %v", err)
	}
	if _, deleted := repo.deletedUsers["admin-1"]; !deleted {
		t.Error("account should be soft-deleted when another platform admin remains")
	}
}

// TestService_DeleteMyAccount_LeavesMembershipsAndOrganizationsUntouched
// is the recovery guarantee the grace period depends on: the immediate
// deletion request must not remove any membership or organization yet,
// so a reactivating login restores everything exactly as it was.
func TestService_DeleteMyAccount_LeavesMembershipsAndOrganizationsUntouched(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Member co-owned org", "")
	repo.AddOrgMembership(context.Background(), org.ID, "owner-1", "role-member", "owner-1") // no-op, already a member via CreateOrganization
	// owner-1 also belongs, as a plain member, to someone else's org.
	otherOrg, _ := svc.CreateOrganization(context.Background(), "other-owner", "Other Co", "")
	repo.AddOrgMembership(context.Background(), otherOrg.ID, "owner-1", "role-member", "other-owner")

	if err := svc.DeleteMyAccount(context.Background(), "owner-1"); err != nil {
		t.Fatalf("DeleteMyAccount: %v", err)
	}

	if _, err := repo.FindMembership(context.Background(), org.ID, "owner-1"); err != nil {
		t.Errorf("owner-1's own-org membership should survive the deletion request: %v", err)
	}
	if _, err := repo.FindMembership(context.Background(), otherOrg.ID, "owner-1"); err != nil {
		t.Errorf("owner-1's other-org membership should survive the deletion request: %v", err)
	}
	if _, err := repo.FindOrganizationByID(context.Background(), org.ID); err != nil {
		t.Errorf("owner-1's solely-owned organization should survive the deletion request: %v", err)
	}
}

// TestService_PurgeExpiredDeletedAccounts_CleansUpAfterGracePeriod
// exercises the sweep DeleteMyAccount defers to: once the grace period
// has lapsed, a solely-owned organization is soft-deleted, a
// plain-member organization membership is removed, and the user row
// itself is anonymized.
func TestService_PurgeExpiredDeletedAccounts_CleansUpAfterGracePeriod(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	usage := &fakeUsageTracker{}
	svc.SetUsageTracker(usage)
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	soleOrg, _ := svc.CreateOrganization(context.Background(), "owner-1", "Solo Co", "")
	otherOrg, _ := svc.CreateOrganization(context.Background(), "other-owner", "Other Co", "")
	repo.AddOrgMembership(context.Background(), otherOrg.ID, "owner-1", "role-member", "other-owner")
	usage.deltas[otherOrg.ID+"|user"] = 2 // other-owner (via CreateOrganization) + owner-1, seeded directly since AddOrgMembership here bypasses AcceptInvite's own tracking
	repo.platformAdmins["owner-1"] = true
	repo.platformAdmins["another-admin"] = true // otherwise DeleteMyAccount itself would block as the last admin

	if err := svc.DeleteMyAccount(context.Background(), "owner-1"); err != nil {
		t.Fatalf("DeleteMyAccount: %v", err)
	}
	// Simulate the grace period having already lapsed.
	repo.deletedUsers["owner-1"] = time.Now().Add(-31 * 24 * time.Hour)

	purged, err := svc.PurgeExpiredDeletedAccounts(context.Background())
	if err != nil {
		t.Fatalf("PurgeExpiredDeletedAccounts: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged = %d, want 1", purged)
	}
	if _, err := repo.FindOrganizationByID(context.Background(), soleOrg.ID); !errors.Is(err, ErrOrganizationNotFound) {
		t.Errorf("solely-owned organization should be soft-deleted by the purge, FindOrganizationByID error = %v", err)
	}
	if _, err := repo.FindMembership(context.Background(), otherOrg.ID, "owner-1"); !errors.Is(err, ErrNotAMember) {
		t.Errorf("membership in the other organization should be removed by the purge, FindMembership error = %v", err)
	}
	if got := usage.deltas[otherOrg.ID+"|user"]; got != 1 {
		t.Errorf("%s|user usage after purge = %d, want 1 (back down after removing owner-1's membership)", otherOrg.ID, got)
	}
	if repo.platformAdmins["owner-1"] {
		t.Error("platform-admin grant should be dropped by the purge")
	}
	if !repo.anonymizedUsers["owner-1"] {
		t.Error("user row should be anonymized by the purge")
	}
}

// TestService_PurgeExpiredDeletedAccounts_SkipsAccountsStillWithinGracePeriod
// makes sure the sweep only acts on accounts whose grace period has
// actually lapsed — a just-deleted account must stay fully recoverable.
func TestService_PurgeExpiredDeletedAccounts_SkipsAccountsStillWithinGracePeriod(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})
	svc.SetSessionRevoker(&fakeSessionRevoker{})

	svc.CreateOrganization(context.Background(), "owner-1", "Solo Co", "")
	if err := svc.DeleteMyAccount(context.Background(), "owner-1"); err != nil {
		t.Fatalf("DeleteMyAccount: %v", err)
	}

	purged, err := svc.PurgeExpiredDeletedAccounts(context.Background())
	if err != nil {
		t.Fatalf("PurgeExpiredDeletedAccounts: %v", err)
	}
	if purged != 0 {
		t.Errorf("purged = %d, want 0 (still within the grace period)", purged)
	}
	if repo.anonymizedUsers["owner-1"] {
		t.Error("user row should not be anonymized before the grace period lapses")
	}
}

func TestService_AcceptInvite_RejectsEmailMismatch(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{granted: map[string]bool{"owner-1|org-1|member.invite": true}}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	invite, err := svc.CreateInvite(context.Background(), "owner-1", org.ID, "invited@example.com", "role-member", nil)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	_, err = svc.AcceptInvite(context.Background(), "user-2", "someone-else@example.com", invite.Token)
	if !errors.Is(err, ErrInviteEmailMismatch) {
		t.Fatalf("AcceptInvite error = %v, want ErrInviteEmailMismatch", err)
	}
}

func TestService_AcceptInvite_RejectsExpired(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	repo.invites["tok-expired"] = Invite{
		ID: "invite-1", OrganizationID: "org-1", Email: "invited@example.com",
		RoleID: "role-member", Token: "tok-expired", ExpiresAt: time.Now().Add(-time.Hour),
	}

	_, err := svc.AcceptInvite(context.Background(), "user-2", "invited@example.com", "tok-expired")
	if !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("AcceptInvite error = %v, want ErrInviteExpired", err)
	}
}

func TestService_AcceptInvite_RejectsAlreadyAccepted(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	acceptedAt := time.Now().Add(-time.Minute)
	repo.invites["tok-used"] = Invite{
		ID: "invite-1", OrganizationID: "org-1", Email: "invited@example.com",
		RoleID: "role-member", Token: "tok-used", ExpiresAt: time.Now().Add(time.Hour), AcceptedAt: &acceptedAt,
	}

	_, err := svc.AcceptInvite(context.Background(), "user-2", "invited@example.com", "tok-used")
	if !errors.Is(err, ErrInviteAlreadyAccepted) {
		t.Fatalf("AcceptInvite error = %v, want ErrInviteAlreadyAccepted", err)
	}
}

func TestService_AcceptInvite_Success(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{granted: map[string]bool{"owner-1|org-1|member.invite": true}}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	usage := &fakeUsageTracker{}
	svc.SetUsageTracker(usage)

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	invite, err := svc.CreateInvite(context.Background(), "owner-1", org.ID, "invited@example.com",
		"role-member", []ProjectScope{{ProjectID: "project-1", RoleID: "role-collaborator"}})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	// Case-insensitive match (citext semantics), matching organizations.Invite.Email's source column.
	acceptedOrg, err := svc.AcceptInvite(context.Background(), "user-2", "INVITED@example.com", invite.Token)
	if err != nil {
		t.Fatalf("AcceptInvite: %v", err)
	}
	if acceptedOrg.ID != org.ID {
		t.Errorf("AcceptInvite organization = %s, want %s", acceptedOrg.ID, org.ID)
	}

	membership, err := repo.FindMembership(context.Background(), org.ID, "user-2")
	if err != nil {
		t.Fatalf("expected an org membership after accepting, got: %v", err)
	}
	if membership.RoleID != "role-member" {
		t.Errorf("membership role = %s, want role-member", membership.RoleID)
	}
	if len(repo.projectMemberships) != 1 {
		t.Errorf("expected 1 project membership from project_scopes, got %d", len(repo.projectMemberships))
	}
	// Owner (from CreateOrganization) + the newly accepted member.
	if got := usage.deltas[org.ID+"|user"]; got != 2 {
		t.Errorf("expected %s|user tracked as 2 (owner + accepted member), got %d", org.ID, got)
	}

	_, reAccept := svc.AcceptInvite(context.Background(), "user-3", "invited@example.com", invite.Token)
	if !errors.Is(reAccept, ErrInviteAlreadyAccepted) {
		t.Errorf("re-accepting a consumed invite = %v, want ErrInviteAlreadyAccepted", reAccept)
	}
}

func TestService_AcceptInvite_RejectsIfAlreadyMember(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	org, _ := svc.CreateOrganization(context.Background(), "owner-1", "Acme", "")
	// An invite addressed to the org's own owner, at the owner's real
	// profile email — accepting it should fail because owner-1 is already
	// a member, not because of an email mismatch.
	repo.invites["tok-self"] = Invite{
		ID: "invite-1", OrganizationID: org.ID, Email: "owner-1@example.com",
		RoleID: "role-member", Token: "tok-self", ExpiresAt: time.Now().Add(time.Hour),
	}

	_, err := svc.AcceptInvite(context.Background(), "owner-1", "owner-1@example.com", "tok-self")
	if !errors.Is(err, ErrAlreadyMember) {
		t.Fatalf("AcceptInvite error = %v, want ErrAlreadyMember", err)
	}
}

func TestService_RemovePlatformAdmin_ProtectsLastAdmin(t *testing.T) {
	repo := newFakeRepository()
	repo.platformAdmins["admin-1"] = true
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	err := svc.RemovePlatformAdmin(context.Background(), "admin-1", "admin-1")
	if !errors.Is(err, ErrCannotRemoveLastPlatformAdmin) {
		t.Fatalf("RemovePlatformAdmin error = %v, want ErrCannotRemoveLastPlatformAdmin", err)
	}
}

func TestService_RemovePlatformAdmin_RequiresCallerToBeAdmin(t *testing.T) {
	repo := newFakeRepository()
	repo.platformAdmins["admin-1"] = true
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	err := svc.RemovePlatformAdmin(context.Background(), "not-an-admin", "admin-1")
	if !errors.Is(err, ErrNotPlatformAdmin) {
		t.Fatalf("RemovePlatformAdmin error = %v, want ErrNotPlatformAdmin", err)
	}
}

func TestService_RemovePlatformAdmin_AllowsRemovalWhenMoreThanOne(t *testing.T) {
	repo := newFakeRepository()
	repo.platformAdmins["admin-1"] = true
	repo.platformAdmins["admin-2"] = true
	svc := NewService(repo, fakePermissionChecker{}, &fakeEmailSender{}, "http://localhost:5173")
	svc.SetSubscriptionSeeder(&fakeSubscriptionSeeder{})
	svc.SetUsageTracker(&fakeUsageTracker{})

	if err := svc.RemovePlatformAdmin(context.Background(), "admin-1", "admin-2"); err != nil {
		t.Fatalf("RemovePlatformAdmin: %v", err)
	}
	if repo.platformAdmins["admin-2"] {
		t.Error("admin-2 should have been removed")
	}
}
