package projects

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
	projects    map[string]Project
	memberships map[string]Membership // "projectID|userID" -> membership
	links       map[string]OrganizationLink
	categories  map[string]ProjectCategory
	nextSeq     int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		projects:    map[string]Project{},
		memberships: map[string]Membership{},
		links:       map[string]OrganizationLink{},
		categories:  map[string]ProjectCategory{},
	}
}

func (f *fakeRepository) ListProjectCategories(ctx context.Context) ([]ProjectCategory, error) {
	var out []ProjectCategory
	for _, c := range f.categories {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeRepository) CreateProjectCategory(ctx context.Context, c ProjectCategory) (ProjectCategory, error) {
	c.ID = f.nextID("category")
	f.categories[c.ID] = c
	return c, nil
}

func (f *fakeRepository) FindProjectCategoryByID(ctx context.Context, categoryID string) (ProjectCategory, error) {
	c, ok := f.categories[categoryID]
	if !ok {
		return ProjectCategory{}, ErrCategoryNotFound
	}
	return c, nil
}

func (f *fakeRepository) DeleteProjectCategory(ctx context.Context, categoryID string) error {
	for _, p := range f.projects {
		if p.CategoryID != nil && *p.CategoryID == categoryID {
			return ErrCategoryInUse
		}
	}
	if _, ok := f.categories[categoryID]; !ok {
		return ErrCategoryNotFound
	}
	delete(f.categories, categoryID)
	return nil
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) CreateProject(ctx context.Context, p Project) (Project, error) {
	p.ID = f.nextID("project")
	f.projects[p.ID] = p
	f.memberships[p.ID+"|"+p.CreatedBy] = Membership{
		ID: f.nextID("mem"), ProjectID: p.ID, UserID: p.CreatedBy,
		OrganizationID: p.OrganizationID, RoleID: "role-manager", RoleName: "manager", IsActive: true,
	}
	return p, nil
}

func (f *fakeRepository) FindProjectByID(ctx context.Context, projectID string) (Project, error) {
	p, ok := f.projects[projectID]
	if !ok {
		return Project{}, ErrProjectNotFound
	}
	return p, nil
}

// UpdateProject mirrors the real Postgres adapter's column-by-column
// semantics: name and is_finished always come from p, and every other
// field is taken from p only when fields marks it true — otherwise
// existing's value survives untouched.
func (f *fakeRepository) UpdateProject(ctx context.Context, projectID string, p Project, fields ProjectFields) (Project, error) {
	existing, ok := f.projects[projectID]
	if !ok {
		return Project{}, ErrProjectNotFound
	}
	existing.Name = p.Name
	existing.IsFinished = p.IsFinished
	if fields.Address {
		existing.Address = p.Address
	}
	if fields.Latitude {
		existing.Latitude = p.Latitude
	}
	if fields.Longitude {
		existing.Longitude = p.Longitude
	}
	if fields.InvestmentAmount {
		existing.InvestmentAmount = p.InvestmentAmount
	}
	if fields.SurfaceArea {
		existing.SurfaceArea = p.SurfaceArea
	}
	if fields.StartedAt {
		existing.StartedAt = p.StartedAt
	}
	if fields.FinishedAt {
		existing.FinishedAt = p.FinishedAt
	}
	f.projects[projectID] = existing
	return existing, nil
}

func (f *fakeRepository) ConfirmLocation(ctx context.Context, projectID string, latitude, longitude float64, recordedBy string) (Project, error) {
	existing, ok := f.projects[projectID]
	if !ok {
		return Project{}, ErrProjectNotFound
	}
	existing.Latitude = &latitude
	existing.Longitude = &longitude
	existing.LocationRecordedBy = &recordedBy
	now := time.Now()
	existing.LocationRecordedAt = &now
	f.projects[projectID] = existing
	return existing, nil
}

func (f *fakeRepository) SoftDeleteProject(ctx context.Context, projectID string) error {
	if _, ok := f.projects[projectID]; !ok {
		return ErrProjectNotFound
	}
	delete(f.projects, projectID)
	return nil
}

func (f *fakeRepository) ListProjectsByOrganization(ctx context.Context, organizationID string) ([]Project, error) {
	var out []Project
	for _, p := range f.projects {
		if p.OrganizationID == organizationID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakeRepository) AddProgressSnapshot(ctx context.Context, s ProgressSnapshot) (ProgressSnapshot, error) {
	s.ID = f.nextID("snapshot")
	return s, nil
}

func (f *fakeRepository) ListProgressSnapshots(ctx context.Context, projectID string) ([]ProgressSnapshot, error) {
	return nil, nil
}

func (f *fakeRepository) LinkOrganization(ctx context.Context, link OrganizationLink) (OrganizationLink, error) {
	link.ID = f.nextID("link")
	link.IsActive = true
	f.links[link.ID] = link
	return link, nil
}

func (f *fakeRepository) FindOrganizationLink(ctx context.Context, projectID, organizationID string) (OrganizationLink, error) {
	for _, l := range f.links {
		if l.ProjectID == projectID && l.OrganizationID == organizationID && l.IsActive {
			return l, nil
		}
	}
	return OrganizationLink{}, ErrOrganizationLinkNotFound
}

func (f *fakeRepository) FindOrganizationLinkByID(ctx context.Context, linkID string) (OrganizationLink, error) {
	l, ok := f.links[linkID]
	if !ok {
		return OrganizationLink{}, ErrOrganizationLinkNotFound
	}
	return l, nil
}

func (f *fakeRepository) ListOrganizationLinks(ctx context.Context, projectID string) ([]OrganizationLink, error) {
	var out []OrganizationLink
	for _, l := range f.links {
		if l.ProjectID == projectID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeRepository) DeactivateOrganizationLink(ctx context.Context, linkID string) error {
	l, ok := f.links[linkID]
	if !ok {
		return ErrOrganizationLinkNotFound
	}
	l.IsActive = false
	f.links[linkID] = l
	return nil
}

func (f *fakeRepository) AddMembership(ctx context.Context, m Membership) (Membership, error) {
	key := m.ProjectID + "|" + m.UserID
	if _, exists := f.memberships[key]; exists {
		return Membership{}, ErrAlreadyMember
	}
	m.ID = f.nextID("mem")
	m.IsActive = true
	f.memberships[key] = m
	return m, nil
}

func (f *fakeRepository) FindMembership(ctx context.Context, projectID, userID string) (Membership, error) {
	m, ok := f.memberships[projectID+"|"+userID]
	if !ok || !m.IsActive {
		return Membership{}, ErrNotAMember
	}
	return m, nil
}

func (f *fakeRepository) ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error) {
	var ids []string
	for _, m := range f.memberships {
		if m.UserID == userID && m.IsActive {
			ids = append(ids, m.ProjectID)
		}
	}
	return ids, nil
}

func (f *fakeRepository) ListMemberships(ctx context.Context, projectID string) ([]Membership, error) {
	var out []Membership
	for _, m := range f.memberships {
		if m.ProjectID == projectID && m.IsActive {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeRepository) UpdateMembershipRole(ctx context.Context, projectID, userID, roleID string) error {
	key := projectID + "|" + userID
	m, ok := f.memberships[key]
	if !ok {
		return ErrMembershipNotFound
	}
	m.RoleID = roleID
	f.memberships[key] = m
	return nil
}

func (f *fakeRepository) DeactivateMembership(ctx context.Context, projectID, userID, disabledBy string) error {
	key := projectID + "|" + userID
	m, ok := f.memberships[key]
	if !ok {
		return ErrMembershipNotFound
	}
	m.IsActive = false
	f.memberships[key] = m
	return nil
}

// fakeOrgPermissionChecker and fakeProjectPermissionChecker grant exactly
// what's listed, regardless of who asks — Service's own orchestration is
// what these tests exercise, not rbac's own permission evaluation
// (covered by rbac/service_test.go).
type fakeOrgPermissionChecker struct {
	granted map[string]bool // "userID|orgID|key"
}

func (f fakeOrgPermissionChecker) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+organizationID+"|"+permissionKey], nil
}

type fakeProjectPermissionChecker struct {
	granted map[string]bool // "userID|projectID|key"
}

func (f fakeProjectPermissionChecker) CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+projectID+"|"+permissionKey], nil
}

// fakeCeilingChecker: roleA is "within" roleB if roleB is in withinOf[roleA].
type fakeCeilingChecker struct {
	withinOf map[string]map[string]bool
}

func (f fakeCeilingChecker) RoleWithinCeiling(ctx context.Context, candidateRoleID, ceilingRoleID string) (bool, error) {
	return f.withinOf[candidateRoleID][ceilingRoleID], nil
}

// fakeRoleCatalog returns whatever's registered for an organizationID,
// regardless of scope — Service.ListAssignableRoles always asks for
// ScopeProject, so these tests don't need to distinguish scopes.
type fakeRoleCatalog struct {
	rolesByOrg map[string][]AssignableRole
}

func (f fakeRoleCatalog) ListAssignableRoles(ctx context.Context, organizationID string) ([]AssignableRole, error) {
	return f.rolesByOrg[organizationID], nil
}

// fakeUsageTracker is an in-memory UsageTracker — these tests only need
// Service's calls to it not to fail, not to assert on billing semantics
// (that's billing/postgres's own IncrementUsage tests).
type fakeUsageTracker struct {
	deltas map[string]int // "organizationID|assetType" -> running total
}

func newFakeUsageTracker() *fakeUsageTracker {
	return &fakeUsageTracker{deltas: map[string]int{}}
}

func (f *fakeUsageTracker) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	f.deltas[organizationID+"|"+assetType] += delta
	return nil
}

// fakePlatformAdminChecker treats every userID in admins as a platform
// admin — a nil/empty set means nobody is, the common case for tests
// that don't exercise category management.
type fakePlatformAdminChecker struct {
	admins map[string]bool
}

func (f fakePlatformAdminChecker) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.admins[userID], nil
}

func newTestService(repo Repository, orgGranted, projectGranted map[string]bool, within map[string]map[string]bool) *Service {
	return newTestServiceWithRoles(repo, orgGranted, projectGranted, within, nil)
}

func newTestServiceWithRoles(repo Repository, orgGranted, projectGranted map[string]bool, within map[string]map[string]bool, rolesByOrg map[string][]AssignableRole) *Service {
	return NewService(repo, fakeOrgPermissionChecker{granted: orgGranted}, fakeProjectPermissionChecker{granted: projectGranted}, fakeCeilingChecker{withinOf: within}, fakeRoleCatalog{rolesByOrg: rolesByOrg}, newFakeUsageTracker(), fakePlatformAdminChecker{})
}

func TestService_CreateProject_RequiresOrgPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{}, nil, nil)

	_, err := svc.CreateProject(context.Background(), "user-1", "org-1", Project{Name: "Tower"})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("CreateProject error = %v, want ErrPermissionDenied", err)
	}
}

func TestService_CreateProject_CreatorBecomesManager(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"user-1|org-1|project.create": true}, nil, nil)

	p, err := svc.CreateProject(context.Background(), "user-1", "org-1", Project{Name: "Tower"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	m, err := repo.FindMembership(context.Background(), p.ID, "user-1")
	if err != nil {
		t.Fatalf("expected the creator to have a membership: %v", err)
	}
	if m.RoleName != "manager" {
		t.Errorf("creator role = %s, want manager", m.RoleName)
	}
}

func TestService_CreateProject_TracksUsage(t *testing.T) {
	repo := newFakeRepository()
	usage := newFakeUsageTracker()
	svc := NewService(repo, fakeOrgPermissionChecker{granted: map[string]bool{"user-1|org-1|project.create": true}},
		fakeProjectPermissionChecker{}, fakeCeilingChecker{}, fakeRoleCatalog{}, usage, fakePlatformAdminChecker{})

	if _, err := svc.CreateProject(context.Background(), "user-1", "org-1", Project{Name: "Tower"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if got := usage.deltas["org-1|project"]; got != 1 {
		t.Errorf("usage delta for org-1|project = %d, want 1", got)
	}
}

func TestService_DeleteProject_TracksUsage(t *testing.T) {
	repo := newFakeRepository()
	usage := newFakeUsageTracker()
	svc := NewService(repo, fakeOrgPermissionChecker{granted: map[string]bool{"user-1|org-1|project.create": true}},
		fakeProjectPermissionChecker{granted: map[string]bool{"user-1|project-1|project.delete": true}}, fakeCeilingChecker{}, fakeRoleCatalog{}, usage, fakePlatformAdminChecker{})

	// fakeRepository.nextID is a deterministic counter starting at 1, so a
	// fresh repo's first created project is always "project-1" — matching
	// the permission check granted above.
	p, err := svc.CreateProject(context.Background(), "user-1", "org-1", Project{Name: "Tower"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if err := svc.DeleteProject(context.Background(), "user-1", p.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if got := usage.deltas["org-1|project"]; got != 0 {
		t.Errorf("usage delta for org-1|project = %d, want 0 (created then deleted)", got)
	}
}

// TestService_UpdateProject_OnlyWritesFieldsMarked guards the fix for a
// real bug: PATCH /projects/{id} used to always overwrite every optional
// column, so a client that only meant to rename a project silently wiped
// its address, dates, and numbers back to empty. A caller must now name
// which fields it's actually sending (ProjectFields) for them to change
// at all — everything else survives.
func TestService_UpdateProject_OnlyWritesFieldsMarked(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	investment := 1000.0
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{
		Name: "Tower", Address: []byte(`{"city":"Madrid"}`), InvestmentAmount: &investment,
	})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.update": true,
	}}

	// Rename only: fields all false means address/investment_amount
	// aren't in this request, so they must come back untouched.
	updated, err := svc.UpdateProject(context.Background(), "creator", p.ID, Project{Name: "Tower II"}, ProjectFields{})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if updated.Name != "Tower II" {
		t.Errorf("Name = %q, want Tower II", updated.Name)
	}
	if string(updated.Address) != `{"city":"Madrid"}` {
		t.Errorf("Address = %q, want it left untouched", updated.Address)
	}
	if updated.InvestmentAmount == nil || *updated.InvestmentAmount != 1000.0 {
		t.Errorf("InvestmentAmount = %v, want it left untouched at 1000", updated.InvestmentAmount)
	}

	// Now actually clear the address by naming it in fields with a nil value.
	cleared, err := svc.UpdateProject(context.Background(), "creator", p.ID, Project{Name: "Tower II"}, ProjectFields{Address: true})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if len(cleared.Address) != 0 {
		t.Errorf("Address = %q, want cleared", cleared.Address)
	}
	if cleared.InvestmentAmount == nil || *cleared.InvestmentAmount != 1000.0 {
		t.Errorf("InvestmentAmount = %v, want still untouched at 1000", cleared.InvestmentAmount)
	}
}

func TestService_AddMembership_OwningOrgNeedsNoCeilingCheck(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)

	p, err := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	m, err := svc.AddMembership(context.Background(), "creator", p.ID, "user-2", "org-1", "role-collaborator")
	if err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if m.OrganizationLinkID != "" {
		t.Errorf("a member joining through the owning organization should have no OrganizationLinkID, got %q", m.OrganizationLinkID)
	}
}

func TestService_AddMembership_ExternalOrgRequiresActiveLink(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	_, err := svc.AddMembership(context.Background(), "creator", p.ID, "user-2", "org-2", "role-inspector")
	if !errors.Is(err, ErrOrganizationLinkNotFound) {
		t.Fatalf("AddMembership error = %v, want ErrOrganizationLinkNotFound", err)
	}
}

func TestService_AddMembership_RejectsRoleExceedingCeiling(t *testing.T) {
	repo := newFakeRepository()
	within := map[string]map[string]bool{
		"role-manager": {"role-observer-ceiling": false},
	}
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, within)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	if _, err := repo.LinkOrganization(context.Background(), OrganizationLink{
		ProjectID: p.ID, OrganizationID: "org-2", CeilingRoleID: "role-observer-ceiling",
	}); err != nil {
		t.Fatalf("seeding link: %v", err)
	}

	_, err := svc.AddMembership(context.Background(), "creator", p.ID, "user-2", "org-2", "role-manager")
	if !errors.Is(err, ErrRoleExceedsCeiling) {
		t.Fatalf("AddMembership error = %v, want ErrRoleExceedsCeiling", err)
	}
}

func TestService_AddMembership_AcceptsRoleWithinCeiling(t *testing.T) {
	repo := newFakeRepository()
	within := map[string]map[string]bool{
		"role-observer": {"role-inspector-ceiling": true},
	}

	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, within)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	link, err := repo.LinkOrganization(context.Background(), OrganizationLink{
		ProjectID: p.ID, OrganizationID: "org-2", CeilingRoleID: "role-inspector-ceiling",
	})
	if err != nil {
		t.Fatalf("seeding link: %v", err)
	}

	m, err := svc.AddMembership(context.Background(), "creator", p.ID, "user-2", "org-2", "role-observer")
	if err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if m.OrganizationLinkID != link.ID {
		t.Errorf("membership.OrganizationLinkID = %q, want %q", m.OrganizationLinkID, link.ID)
	}
}

func TestService_LinkOrganization_RejectsLinkingOwningOrganization(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	_, err := svc.LinkOrganization(context.Background(), "creator", p.ID, "org-1", "collaborator", "role-x")
	if !errors.Is(err, ErrCannotLinkOwningOrganization) {
		t.Fatalf("LinkOrganization error = %v, want ErrCannotLinkOwningOrganization", err)
	}
}

func TestService_UpdateMembershipRole_RechecksCeilingForExternalMember(t *testing.T) {
	repo := newFakeRepository()
	within := map[string]map[string]bool{
		"role-observer": {"role-ceiling": true},
		"role-manager":  {"role-ceiling": false},
	}
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, within)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	link, _ := repo.LinkOrganization(context.Background(), OrganizationLink{
		ProjectID: p.ID, OrganizationID: "org-2", CeilingRoleID: "role-ceiling",
	})
	_, err := repo.AddMembership(context.Background(), Membership{
		ProjectID: p.ID, UserID: "user-2", OrganizationID: "org-2", OrganizationLinkID: link.ID, RoleID: "role-observer",
	})
	if err != nil {
		t.Fatalf("seeding membership: %v", err)
	}

	err = svc.UpdateMembershipRole(context.Background(), "creator", p.ID, "user-2", "role-manager")
	if !errors.Is(err, ErrRoleExceedsCeiling) {
		t.Fatalf("UpdateMembershipRole error = %v, want ErrRoleExceedsCeiling", err)
	}
}

func TestService_UpdateMembershipRole_OwningOrgMemberSkipsCeilingCheck(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	_, err := repo.AddMembership(context.Background(), Membership{
		ProjectID: p.ID, UserID: "user-2", OrganizationID: "org-1", RoleID: "role-collaborator",
	})
	if err != nil {
		t.Fatalf("seeding membership: %v", err)
	}

	if err := svc.UpdateMembershipRole(context.Background(), "creator", p.ID, "user-2", "role-manager"); err != nil {
		t.Fatalf("UpdateMembershipRole: %v", err)
	}
}

func TestService_IsProjectMember(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)

	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})

	isMember, err := svc.IsProjectMember(context.Background(), "creator", p.ID)
	if err != nil {
		t.Fatalf("IsProjectMember: %v", err)
	}
	if !isMember {
		t.Error("the project's creator should be a member")
	}

	isMember, err = svc.IsProjectMember(context.Background(), "stranger", p.ID)
	if err != nil {
		t.Fatalf("IsProjectMember: %v", err)
	}
	if isMember {
		t.Error("a user with no membership row should not be reported as a member")
	}
}

func TestService_RemoveMembership_RefusesToRemoveTheLastMember(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	if err := svc.RemoveMembership(context.Background(), "creator", p.ID, "creator"); !errors.Is(err, ErrLastMember) {
		t.Fatalf("RemoveMembership error = %v, want ErrLastMember", err)
	}
	if _, err := repo.FindMembership(context.Background(), p.ID, "creator"); err != nil {
		t.Errorf("the last member should still be active after a refused removal: %v", err)
	}
}

func TestService_RemoveMembership_AllowsRemovingWhenAnotherMemberRemains(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}
	if _, err := svc.AddMembership(context.Background(), "creator", p.ID, "user-2", "org-1", "role-collaborator"); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	if err := svc.RemoveMembership(context.Background(), "creator", p.ID, "user-2"); err != nil {
		t.Fatalf("RemoveMembership: %v", err)
	}
	if _, err := repo.FindMembership(context.Background(), p.ID, "user-2"); !errors.Is(err, ErrNotAMember) {
		t.Errorf("expected user-2's membership to be deactivated, got %v", err)
	}
}

func TestService_ConfirmLocation_RequiresConfirmLocationPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})

	_, err := svc.ConfirmLocation(context.Background(), "field-worker", p.ID, 1.5, 2.5)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("ConfirmLocation error = %v, want ErrPermissionDenied", err)
	}

	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"field-worker|" + p.ID + "|project.confirm_location": true,
	}}
	updated, err := svc.ConfirmLocation(context.Background(), "field-worker", p.ID, 1.5, 2.5)
	if err != nil {
		t.Fatalf("ConfirmLocation: %v", err)
	}
	if updated.Latitude == nil || *updated.Latitude != 1.5 {
		t.Errorf("Latitude = %v, want 1.5", updated.Latitude)
	}
	if updated.LocationRecordedBy == nil || *updated.LocationRecordedBy != "field-worker" {
		t.Errorf("LocationRecordedBy = %v, want field-worker", updated.LocationRecordedBy)
	}
	if updated.LocationRecordedAt == nil {
		t.Error("LocationRecordedAt should be set")
	}
}

func TestService_AddProgressSnapshot_RequiresLogProgressPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})

	// project.update alone (the manager-only gate this used to share) is
	// deliberately not enough anymore.
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.update": true,
	}}
	_, err := svc.AddProgressSnapshot(context.Background(), "creator", ProgressSnapshot{ProjectID: p.ID, Percent: 50})
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("AddProgressSnapshot error = %v, want ErrPermissionDenied", err)
	}

	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"field-worker|" + p.ID + "|project.log_progress": true,
	}}
	_, err = svc.AddProgressSnapshot(context.Background(), "field-worker", ProgressSnapshot{ProjectID: p.ID, Percent: 50})
	if err != nil {
		t.Fatalf("AddProgressSnapshot: %v", err)
	}
}

func TestService_ListAssignableRoles_RequiresManageTeamPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, map[string]bool{"creator|org-1|project.create": true}, nil, nil)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})

	_, err := svc.ListAssignableRoles(context.Background(), "creator", p.ID)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("ListAssignableRoles error = %v, want ErrPermissionDenied", err)
	}
}

func TestService_ListAssignableRoles_ReturnsTheOwningOrganizationsRoles(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestServiceWithRoles(repo,
		map[string]bool{"creator|org-1|project.create": true}, nil, nil,
		map[string][]AssignableRole{"org-1": {{ID: "role-manager", Name: "manager", IsSystem: true}}},
	)
	p, _ := svc.CreateProject(context.Background(), "creator", "org-1", Project{Name: "Tower"})
	svc.projectPerms = fakeProjectPermissionChecker{granted: map[string]bool{
		"creator|" + p.ID + "|project.manage_team": true,
	}}

	roles, err := svc.ListAssignableRoles(context.Background(), "creator", p.ID)
	if err != nil {
		t.Fatalf("ListAssignableRoles: %v", err)
	}
	if len(roles) != 1 || roles[0].ID != "role-manager" {
		t.Fatalf("ListAssignableRoles = %v, want the roles registered for org-1", roles)
	}
}

func TestService_CreateProjectCategory_RequiresPlatformAdmin(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeOrgPermissionChecker{}, fakeProjectPermissionChecker{}, fakeCeilingChecker{}, fakeRoleCatalog{}, newFakeUsageTracker(), fakePlatformAdminChecker{})

	if _, err := svc.CreateProjectCategory(context.Background(), "user-1", "Mining", 1); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("CreateProjectCategory error = %v, want ErrPermissionDenied", err)
	}
}

func TestService_CreateAndListProjectCategory_PlatformAdmin(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeOrgPermissionChecker{}, fakeProjectPermissionChecker{}, fakeCeilingChecker{}, fakeRoleCatalog{}, newFakeUsageTracker(),
		fakePlatformAdminChecker{admins: map[string]bool{"admin-1": true}})

	created, err := svc.CreateProjectCategory(context.Background(), "admin-1", "Mining", 1)
	if err != nil {
		t.Fatalf("CreateProjectCategory: %v", err)
	}
	if created.Label != "Mining" {
		t.Errorf("created category label = %q, want Mining", created.Label)
	}

	list, err := svc.ListProjectCategories(context.Background())
	if err != nil {
		t.Fatalf("ListProjectCategories: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListProjectCategories = %v, want just the created category", list)
	}
}

func TestService_DeleteProjectCategory_RefusesWhileInUse(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeOrgPermissionChecker{granted: map[string]bool{"admin-1|org-1|project.create": true}},
		fakeProjectPermissionChecker{}, fakeCeilingChecker{}, fakeRoleCatalog{}, newFakeUsageTracker(),
		fakePlatformAdminChecker{admins: map[string]bool{"admin-1": true}})

	category, err := svc.CreateProjectCategory(context.Background(), "admin-1", "Mining", 1)
	if err != nil {
		t.Fatalf("CreateProjectCategory: %v", err)
	}
	categoryID := category.ID
	if _, err := svc.CreateProject(context.Background(), "admin-1", "org-1", Project{Name: "Pit", CategoryID: &categoryID}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if err := svc.DeleteProjectCategory(context.Background(), "admin-1", category.ID); !errors.Is(err, ErrCategoryInUse) {
		t.Fatalf("DeleteProjectCategory error = %v, want ErrCategoryInUse", err)
	}
}
