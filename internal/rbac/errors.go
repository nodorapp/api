package rbac

import "errors"

var (
	// ErrPermissionDenied means the acting user lacks the permission
	// required for the operation.
	ErrPermissionDenied = errors.New("permission denied")

	// ErrRoleNotFound means the referenced role id doesn't exist.
	ErrRoleNotFound = errors.New("role not found")

	// ErrSystemRoleImmutable means an attempt was made to edit or delete a
	// system role (organization_id IS NULL) through the custom-roles API.
	// System roles are seeded by migration (ADR-0025) and never editable.
	ErrSystemRoleImmutable = errors.New("system roles cannot be edited or deleted")

	// ErrRoleBelongsToAnotherOrg means the referenced role exists but is a
	// different organization's custom role.
	ErrRoleBelongsToAnotherOrg = errors.New("role belongs to another organization")

	// ErrUnknownPermissionKey means a permission key passed when building
	// or editing a custom role isn't in the catalog.
	ErrUnknownPermissionKey = errors.New("unknown permission key")

	// ErrRoleInUse means a custom role can't be deleted because it's still
	// referenced by a membership or a project's ceiling_role_id.
	ErrRoleInUse = errors.New("role is still assigned to at least one membership")
)
