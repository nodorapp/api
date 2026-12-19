package rbac

import "context"

// Repository persists and queries roles, permissions, and platform admins.
// Implemented by internal/rbac/postgres.
type Repository interface {
	// UserHasOrgPermission reports whether userID's org_memberships role in
	// organizationID carries permissionKey — true unconditionally if that
	// role has is_owner set (ADR-0025).
	UserHasOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)

	// UserHasProjectPermission is UserHasOrgPermission's project-scoped
	// counterpart, checked against project_memberships instead.
	UserHasProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error)

	// ListUserOrgPermissionKeys returns every permission key userID's
	// org_memberships role in organizationID actually carries (every
	// organization-scope key if that role has is_owner set), or an empty
	// slice if userID isn't a member — the self-service counterpart to
	// UserHasOrgPermission's single-key check, for a client that needs to
	// know everything it's allowed to do rather than ask one key at a time.
	ListUserOrgPermissionKeys(ctx context.Context, userID, organizationID string) ([]string, error)

	// ListUserProjectPermissionKeys is ListUserOrgPermissionKeys's
	// project-scoped counterpart, checked against project_memberships
	// instead.
	ListUserProjectPermissionKeys(ctx context.Context, userID, projectID string) ([]string, error)

	// IsPlatformAdmin reports whether userID has a platform_admins row.
	// A platform admin bypasses every permission check (superadmin).
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)

	ListPermissions(ctx context.Context) ([]Permission, error)

	CreateCustomRole(ctx context.Context, organizationID string, scope Scope, name string, permissionKeys []string) (Role, error)
	ListCustomRoles(ctx context.Context, organizationID string) ([]Role, error)

	// ListRolesForScope returns every role assignable within
	// organizationID at scope: the system roles (organization_id IS
	// NULL) plus organizationID's own custom roles, both restricted to
	// scope. Unlike ListCustomRoles, this is meant for populating a role
	// picker, not for role management.
	ListRolesForScope(ctx context.Context, organizationID string, scope Scope) ([]Role, error)

	FindRoleByID(ctx context.Context, roleID string) (Role, error)
	UpdateCustomRole(ctx context.Context, roleID, name string, permissionKeys []string) (Role, error)
	DeleteCustomRole(ctx context.Context, roleID string) error
}
