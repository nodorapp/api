package rbac

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	platformAdmins map[string]bool
	orgPermissions map[string]bool // "userID|orgID|key" -> true
	roles          map[string]Role
	nextSeq        int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		platformAdmins: map[string]bool{},
		orgPermissions: map[string]bool{},
		roles:          map[string]Role{},
	}
}

func (f *fakeRepository) UserHasOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.orgPermissions[userID+"|"+organizationID+"|"+permissionKey], nil
}

func (f *fakeRepository) UserHasProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	return false, nil
}

func (f *fakeRepository) ListUserOrgPermissionKeys(ctx context.Context, userID, organizationID string) ([]string, error) {
	prefix := userID + "|" + organizationID + "|"
	keys := []string{}
	for k, granted := range f.orgPermissions {
		if granted && strings.HasPrefix(k, prefix) {
			keys = append(keys, strings.TrimPrefix(k, prefix))
		}
	}
	return keys, nil
}

func (f *fakeRepository) ListUserProjectPermissionKeys(ctx context.Context, userID, projectID string) ([]string, error) {
	return []string{}, nil
}

func (f *fakeRepository) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.platformAdmins[userID], nil
}

func (f *fakeRepository) ListPermissions(ctx context.Context) ([]Permission, error) {
	return []Permission{
		{ID: 1, Key: "role.manage", Scope: ScopeOrganization, Description: "manage roles"},
		{ID: 2, Key: "project.create", Scope: ScopeOrganization, Description: "create projects"},
		{ID: 3, Key: "checklist.fill", Scope: ScopeProject, Description: "fill checklist"},
	}, nil
}

func (f *fakeRepository) CreateCustomRole(ctx context.Context, organizationID string, scope Scope, name string, permissionKeys []string) (Role, error) {
	f.nextSeq++
	role := Role{
		ID:             "role-" + string(rune('0'+f.nextSeq)),
		OrganizationID: organizationID,
		Scope:          scope,
		Name:           name,
		IsSystem:       false,
		PermissionKeys: permissionKeys,
	}
	f.roles[role.ID] = role
	return role, nil
}

func (f *fakeRepository) ListCustomRoles(ctx context.Context, organizationID string) ([]Role, error) {
	var out []Role
	for _, r := range f.roles {
		if r.OrganizationID == organizationID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeRepository) ListRolesForScope(ctx context.Context, organizationID string, scope Scope) ([]Role, error) {
	var out []Role
	for _, r := range f.roles {
		if r.Scope == scope && (r.OrganizationID == "" || r.OrganizationID == organizationID) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeRepository) FindRoleByID(ctx context.Context, roleID string) (Role, error) {
	r, ok := f.roles[roleID]
	if !ok {
		return Role{}, ErrRoleNotFound
	}
	return r, nil
}

func (f *fakeRepository) UpdateCustomRole(ctx context.Context, roleID, name string, permissionKeys []string) (Role, error) {
	r, ok := f.roles[roleID]
	if !ok {
		return Role{}, ErrRoleNotFound
	}
	r.Name = name
	r.PermissionKeys = permissionKeys
	f.roles[roleID] = r
	return r, nil
}

func (f *fakeRepository) DeleteCustomRole(ctx context.Context, roleID string) error {
	delete(f.roles, roleID)
	return nil
}

func TestService_CheckOrgPermission_PlatformAdminBypassesEverything(t *testing.T) {
	repo := newFakeRepository()
	repo.platformAdmins["admin-user"] = true
	svc := NewService(repo)

	allowed, err := svc.CheckOrgPermission(context.Background(), "admin-user", "org-1", "anything.not.in.catalog")
	if err != nil {
		t.Fatalf("CheckOrgPermission: %v", err)
	}
	if !allowed {
		t.Error("platform admin should bypass every permission check")
	}
}

func TestService_CheckOrgPermission_NonAdminFollowsRolePermissions(t *testing.T) {
	repo := newFakeRepository()
	repo.orgPermissions["user-1|org-1|project.create"] = true
	svc := NewService(repo)

	allowed, err := svc.CheckOrgPermission(context.Background(), "user-1", "org-1", "project.create")
	if err != nil {
		t.Fatalf("CheckOrgPermission: %v", err)
	}
	if !allowed {
		t.Error("expected permission granted via role_permissions")
	}

	denied, err := svc.CheckOrgPermission(context.Background(), "user-1", "org-1", "billing.manage")
	if err != nil {
		t.Fatalf("CheckOrgPermission: %v", err)
	}
	if denied {
		t.Error("expected permission not granted")
	}
}

func TestService_ListMyOrgPermissions_PlatformAdminGetsEveryOrgScopeKey(t *testing.T) {
	repo := newFakeRepository()
	repo.platformAdmins["admin-user"] = true
	svc := NewService(repo)

	keys, err := svc.ListMyOrgPermissions(context.Background(), "admin-user", "org-1")
	if err != nil {
		t.Fatalf("ListMyOrgPermissions: %v", err)
	}
	if len(keys) != 2 || !containsAll(keys, "role.manage", "project.create") {
		t.Errorf("expected every organization-scope key, got %v", keys)
	}
}

func TestService_ListMyOrgPermissions_NonAdminGetsExactlyTheirGrantedKeys(t *testing.T) {
	repo := newFakeRepository()
	repo.orgPermissions["user-1|org-1|project.create"] = true
	svc := NewService(repo)

	keys, err := svc.ListMyOrgPermissions(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("ListMyOrgPermissions: %v", err)
	}
	if len(keys) != 1 || keys[0] != "project.create" {
		t.Errorf("expected exactly [project.create], got %v", keys)
	}
}

func containsAll(haystack []string, wanted ...string) bool {
	set := map[string]bool{}
	for _, k := range haystack {
		set[k] = true
	}
	for _, w := range wanted {
		if !set[w] {
			return false
		}
	}
	return true
}

func TestService_CreateCustomRole_RejectsUnknownPermissionKey(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo)

	_, err := svc.CreateCustomRole(context.Background(), "org-1", ScopeOrganization, "Custom", []string{"made.up.key"})
	if !errors.Is(err, ErrUnknownPermissionKey) {
		t.Fatalf("CreateCustomRole error = %v, want ErrUnknownPermissionKey", err)
	}
}

func TestService_CreateCustomRole_RejectsWrongScopePermission(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo)

	// checklist.fill is project-scoped; requesting it for an
	// organization-scoped role must be rejected.
	_, err := svc.CreateCustomRole(context.Background(), "org-1", ScopeOrganization, "Custom", []string{"checklist.fill"})
	if !errors.Is(err, ErrUnknownPermissionKey) {
		t.Fatalf("CreateCustomRole error = %v, want ErrUnknownPermissionKey (scope mismatch)", err)
	}
}

func TestService_CreateCustomRole_AcceptsValidPermissions(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo)

	role, err := svc.CreateCustomRole(context.Background(), "org-1", ScopeOrganization, "Custom", []string{"role.manage", "project.create"})
	if err != nil {
		t.Fatalf("CreateCustomRole: %v", err)
	}
	if role.Name != "Custom" || len(role.PermissionKeys) != 2 {
		t.Errorf("unexpected role: %+v", role)
	}
}

func TestService_UpdateCustomRole_RejectsSystemRole(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["system-admin"] = Role{ID: "system-admin", OrganizationID: "", Scope: ScopeOrganization, Name: "admin", IsSystem: true}
	svc := NewService(repo)

	_, err := svc.UpdateCustomRole(context.Background(), "org-1", "system-admin", "Hacked Admin", nil)
	if !errors.Is(err, ErrSystemRoleImmutable) {
		t.Fatalf("UpdateCustomRole error = %v, want ErrSystemRoleImmutable", err)
	}
}

func TestService_UpdateCustomRole_RejectsAnotherOrgsRole(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["role-x"] = Role{ID: "role-x", OrganizationID: "org-2", Scope: ScopeOrganization, Name: "Custom"}
	svc := NewService(repo)

	_, err := svc.UpdateCustomRole(context.Background(), "org-1", "role-x", "Renamed", nil)
	if !errors.Is(err, ErrRoleBelongsToAnotherOrg) {
		t.Fatalf("UpdateCustomRole error = %v, want ErrRoleBelongsToAnotherOrg", err)
	}
}

func TestService_DeleteCustomRole_RejectsSystemRole(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["system-admin"] = Role{ID: "system-admin", OrganizationID: "", Scope: ScopeOrganization, Name: "admin", IsSystem: true}
	svc := NewService(repo)

	err := svc.DeleteCustomRole(context.Background(), "org-1", "system-admin")
	if !errors.Is(err, ErrSystemRoleImmutable) {
		t.Fatalf("DeleteCustomRole error = %v, want ErrSystemRoleImmutable", err)
	}
}

func TestService_RoleWithinCeiling_SubsetIsWithin(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["ceiling"] = Role{ID: "ceiling", Scope: ScopeProject, Name: "Inspector", PermissionKeys: []string{"checklist.fill", "observation.create"}}
	repo.roles["candidate"] = Role{ID: "candidate", Scope: ScopeProject, Name: "Observer", PermissionKeys: []string{"checklist.fill"}}
	svc := NewService(repo)

	within, err := svc.RoleWithinCeiling(context.Background(), "candidate", "ceiling")
	if err != nil {
		t.Fatalf("RoleWithinCeiling: %v", err)
	}
	if !within {
		t.Error("a role whose permissions are a subset of the ceiling's should be within it")
	}
}

func TestService_RoleWithinCeiling_ExceedingIsRejected(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["ceiling"] = Role{ID: "ceiling", Scope: ScopeProject, Name: "Observer", PermissionKeys: []string{"checklist.fill"}}
	repo.roles["candidate"] = Role{ID: "candidate", Scope: ScopeProject, Name: "Manager", PermissionKeys: []string{"checklist.fill", "observation.create", "observation.delete"}}
	svc := NewService(repo)

	within, err := svc.RoleWithinCeiling(context.Background(), "candidate", "ceiling")
	if err != nil {
		t.Fatalf("RoleWithinCeiling: %v", err)
	}
	if within {
		t.Error("a role with permissions beyond the ceiling's should not be within it")
	}
}

func TestService_RoleWithinCeiling_OwnerCeilingCoversEverything(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["ceiling"] = Role{ID: "ceiling", Scope: ScopeProject, Name: "Owner", IsOwner: true}
	repo.roles["candidate"] = Role{ID: "candidate", Scope: ScopeProject, Name: "Manager", PermissionKeys: []string{"checklist.fill", "observation.create", "observation.delete"}}
	svc := NewService(repo)

	within, err := svc.RoleWithinCeiling(context.Background(), "candidate", "ceiling")
	if err != nil {
		t.Fatalf("RoleWithinCeiling: %v", err)
	}
	if !within {
		t.Error("an owner ceiling should cover any candidate role")
	}
}

func TestService_RoleWithinCeiling_OwnerCandidateExceedsNonOwnerCeiling(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["ceiling"] = Role{ID: "ceiling", Scope: ScopeProject, Name: "Observer", PermissionKeys: []string{"checklist.fill"}}
	repo.roles["candidate"] = Role{ID: "candidate", Scope: ScopeProject, Name: "Owner", IsOwner: true}
	svc := NewService(repo)

	within, err := svc.RoleWithinCeiling(context.Background(), "candidate", "ceiling")
	if err != nil {
		t.Fatalf("RoleWithinCeiling: %v", err)
	}
	if within {
		t.Error("an owner candidate should exceed a non-owner ceiling")
	}
}

func TestService_ListAssignableRoles_CombinesSystemAndCustomRolesOfThatScope(t *testing.T) {
	repo := newFakeRepository()
	repo.roles["system-manager"] = Role{ID: "system-manager", OrganizationID: "", Scope: ScopeProject, Name: "manager", IsSystem: true}
	repo.roles["custom-reviewer"] = Role{ID: "custom-reviewer", OrganizationID: "org-1", Scope: ScopeProject, Name: "reviewer"}
	repo.roles["other-orgs-role"] = Role{ID: "other-orgs-role", OrganizationID: "org-2", Scope: ScopeProject, Name: "reviewer"}
	repo.roles["system-admin"] = Role{ID: "system-admin", OrganizationID: "", Scope: ScopeOrganization, Name: "admin", IsSystem: true}
	svc := NewService(repo)

	roles, err := svc.ListAssignableRoles(context.Background(), "org-1", ScopeProject)
	if err != nil {
		t.Fatalf("ListAssignableRoles: %v", err)
	}

	var names []string
	for _, r := range roles {
		names = append(names, r.Name)
	}
	if len(roles) != 2 {
		t.Fatalf("ListAssignableRoles returned %d roles, want 2 (system-manager, custom-reviewer): %v", len(roles), names)
	}
	for _, r := range roles {
		if r.ID == "other-orgs-role" {
			t.Error("ListAssignableRoles must not return another organization's custom role")
		}
	}
}
