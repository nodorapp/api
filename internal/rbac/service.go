package rbac

import (
	"context"
	"fmt"
)

// Service is the rbac module's domain core (ADR-0016): it answers
// CheckOrgPermission/CheckProjectPermission for every other module
// (ADR-0025, ADR-0028), and manages each organization's custom roles. It
// depends only on Repository, never on a concrete adapter.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// CheckOrgPermission is the authorization entry point for anything scoped
// to an organization. A platform admin (superadmin) always passes.
func (s *Service) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("checking platform admin status: %w", err)
	}
	if isAdmin {
		return true, nil
	}
	return s.repo.UserHasOrgPermission(ctx, userID, organizationID, permissionKey)
}

// CheckProjectPermission is CheckOrgPermission's project-scoped counterpart.
func (s *Service) CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("checking platform admin status: %w", err)
	}
	if isAdmin {
		return true, nil
	}
	return s.repo.UserHasProjectPermission(ctx, userID, projectID, permissionKey)
}

// ListMyOrgPermissions is CheckOrgPermission widened to every key at
// once: the self-service signal a client needs to decide what to show
// (an invite form, a role picker, a delete button) without probing one
// permission key at a time. A platform admin gets every organization-
// scope key in the catalog, same as CheckOrgPermission's bypass.
func (s *Service) ListMyOrgPermissions(ctx context.Context, userID, organizationID string) ([]string, error) {
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("checking platform admin status: %w", err)
	}
	if isAdmin {
		return s.allPermissionKeys(ctx, ScopeOrganization)
	}
	return s.repo.ListUserOrgPermissionKeys(ctx, userID, organizationID)
}

// ListMyProjectPermissions is ListMyOrgPermissions's project-scoped
// counterpart.
func (s *Service) ListMyProjectPermissions(ctx context.Context, userID, projectID string) ([]string, error) {
	isAdmin, err := s.repo.IsPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("checking platform admin status: %w", err)
	}
	if isAdmin {
		return s.allPermissionKeys(ctx, ScopeProject)
	}
	return s.repo.ListUserProjectPermissionKeys(ctx, userID, projectID)
}

func (s *Service) allPermissionKeys(ctx context.Context, scope Scope) ([]string, error) {
	permissions, err := s.repo.ListPermissions(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing permissions: %w", err)
	}
	keys := make([]string, 0, len(permissions))
	for _, p := range permissions {
		if p.Scope == scope {
			keys = append(keys, p.Key)
		}
	}
	return keys, nil
}

// IsPlatformAdmin reports platform-admin status on its own, for actions
// with no organization or project to check a permission against — e.g.
// managing master checklist templates (checklist_templates.organization_id
// IS NULL), which belong to the platform, not any one organization.
func (s *Service) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return s.repo.IsPlatformAdmin(ctx, userID)
}

// ListPermissions returns the full catalog, so a client can present the
// available permissions when building a custom role.
func (s *Service) ListPermissions(ctx context.Context) ([]Permission, error) {
	return s.repo.ListPermissions(ctx)
}

// CreateCustomRole creates an organization-scoped custom role (ADR-0025).
// Callers (the HTTP adapter) are expected to have already checked the
// acting user has 'role.manage' in organizationID — this method itself
// performs no authorization, consistent with CheckOrgPermission being the
// single authorization entry point other modules call explicitly.
func (s *Service) CreateCustomRole(ctx context.Context, organizationID string, scope Scope, name string, permissionKeys []string) (Role, error) {
	if err := s.validatePermissionKeys(ctx, scope, permissionKeys); err != nil {
		return Role{}, err
	}
	return s.repo.CreateCustomRole(ctx, organizationID, scope, name, permissionKeys)
}

func (s *Service) ListCustomRoles(ctx context.Context, organizationID string) ([]Role, error) {
	return s.repo.ListCustomRoles(ctx, organizationID)
}

// ListAssignableRoles returns the roles a client can offer when assigning
// a member's role at scope within organizationID: system roles plus that
// organization's own custom roles. Unlike ListCustomRoles (gated on
// 'role.manage', for role management itself), this has no permission
// check of its own — callers are expected to gate on whichever permission
// actually lets them assign a role at that scope ('member.invite' for an
// organization membership, 'project.manage_team' for a project one), not
// on 'role.manage', which is a different and stricter capability.
func (s *Service) ListAssignableRoles(ctx context.Context, organizationID string, scope Scope) ([]Role, error) {
	return s.repo.ListRolesForScope(ctx, organizationID, scope)
}

// UpdateCustomRole edits a custom role's name and permission set. Rejects
// editing a system role (ErrSystemRoleImmutable) or a role belonging to a
// different organization (ErrRoleBelongsToAnotherOrg) than organizationID.
func (s *Service) UpdateCustomRole(ctx context.Context, organizationID, roleID, name string, permissionKeys []string) (Role, error) {
	role, err := s.repo.FindRoleByID(ctx, roleID)
	if err != nil {
		return Role{}, err
	}
	if role.IsSystem {
		return Role{}, ErrSystemRoleImmutable
	}
	if role.OrganizationID != organizationID {
		return Role{}, ErrRoleBelongsToAnotherOrg
	}
	if err := s.validatePermissionKeys(ctx, role.Scope, permissionKeys); err != nil {
		return Role{}, err
	}
	return s.repo.UpdateCustomRole(ctx, roleID, name, permissionKeys)
}

func (s *Service) DeleteCustomRole(ctx context.Context, organizationID, roleID string) error {
	role, err := s.repo.FindRoleByID(ctx, roleID)
	if err != nil {
		return err
	}
	if role.IsSystem {
		return ErrSystemRoleImmutable
	}
	if role.OrganizationID != organizationID {
		return ErrRoleBelongsToAnotherOrg
	}
	return s.repo.DeleteCustomRole(ctx, roleID)
}

// RoleWithinCeiling reports whether candidateRoleID's permissions are a
// subset of (or equal to) ceilingRoleID's — ADR-0030's rule for bounding a
// linked organization's members' project roles by their organization's
// ceiling role. An IsOwner ceiling covers everything; an IsOwner candidate
// (not possible for a custom role; only a seeded system role can have
// IsOwner true, and today only an organization-scope one does) covers more
// than any non-owner ceiling and so never fits within one.
func (s *Service) RoleWithinCeiling(ctx context.Context, candidateRoleID, ceilingRoleID string) (bool, error) {
	ceiling, err := s.repo.FindRoleByID(ctx, ceilingRoleID)
	if err != nil {
		return false, fmt.Errorf("finding ceiling role: %w", err)
	}
	if ceiling.IsOwner {
		return true, nil
	}

	candidate, err := s.repo.FindRoleByID(ctx, candidateRoleID)
	if err != nil {
		return false, fmt.Errorf("finding candidate role: %w", err)
	}
	if candidate.IsOwner {
		return false, nil
	}

	ceilingPermissions := make(map[string]bool, len(ceiling.PermissionKeys))
	for _, key := range ceiling.PermissionKeys {
		ceilingPermissions[key] = true
	}
	for _, key := range candidate.PermissionKeys {
		if !ceilingPermissions[key] {
			return false, nil
		}
	}
	return true, nil
}

// validatePermissionKeys rejects unknown keys and keys from the wrong
// scope, instead of letting a typo silently create a role with fewer
// permissions than intended.
func (s *Service) validatePermissionKeys(ctx context.Context, scope Scope, permissionKeys []string) error {
	catalog, err := s.repo.ListPermissions(ctx)
	if err != nil {
		return fmt.Errorf("loading permission catalog: %w", err)
	}

	byKey := make(map[string]Permission, len(catalog))
	for _, p := range catalog {
		byKey[p.Key] = p
	}

	for _, key := range permissionKeys {
		p, ok := byKey[key]
		if !ok {
			return fmt.Errorf("%w: %s", ErrUnknownPermissionKey, key)
		}
		if p.Scope != scope {
			return fmt.Errorf("%w: %s has scope %s, want %s", ErrUnknownPermissionKey, key, p.Scope, scope)
		}
	}
	return nil
}
