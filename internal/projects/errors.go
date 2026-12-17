package projects

import "errors"

var (
	ErrProjectNotFound  = errors.New("project not found")
	ErrNotAMember       = errors.New("user is not a member of this project")
	ErrPermissionDenied = errors.New("permission denied")

	ErrOrganizationLinkNotFound = errors.New("organization link not found")
	ErrAlreadyLinked            = errors.New("organization is already linked to this project")

	// ErrCannotLinkOwningOrganization: project_organizations links an
	// *external* organization (ADR-0025); the project's own owning
	// organization's members join via organization_id alone, with no link
	// row and no ceiling.
	ErrCannotLinkOwningOrganization = errors.New("cannot link the project's own owning organization")

	// ErrRoleExceedsCeiling is ADR-0030's rule: a member joining through a
	// linked organization can't be granted a role with permissions beyond
	// that organization's ceiling role.
	ErrRoleExceedsCeiling = errors.New("role exceeds the linked organization's ceiling")

	ErrMembershipNotFound = errors.New("membership not found")
	ErrAlreadyMember      = errors.New("user is already a member of this project")

	// ErrLastMember guards against orphaning a project: every project needs
	// at least one active member, so the last one can't be removed (the
	// project itself must be deleted instead).
	ErrLastMember = errors.New("cannot remove the project's last member")

	// ErrInvalidRoleOrScope surfaces a rejection from the schema's own
	// enforce_role_scope/enforce_ceiling_role_scope triggers (ADR-0025): a
	// role_id with the wrong scope, or a custom role from the wrong
	// organization. The database is the source of truth for this
	// invariant; this module doesn't duplicate the check, only translates
	// the resulting error.
	ErrInvalidRoleOrScope = errors.New("role is invalid for this scope or organization")

	ErrCategoryNotFound = errors.New("project category not found")

	// ErrCategoryInUse guards a category against being deleted out from
	// under projects that still reference it — same idea as
	// observations.ErrClassificationInUse.
	ErrCategoryInUse = errors.New("project category is still in use by at least one project")
)
