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
