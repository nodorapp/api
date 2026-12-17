package projects

import "context"

// OrgPermissionChecker is used only for project.create, which the catalog
// scopes to the organization (ADR-0025: creating a project is something
// an organization does, not something scoped to a project that doesn't
// exist yet). Implemented by rbac.Service.
type OrgPermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// ProjectPermissionChecker is the authorization entry point for every
// other mutating action in this module. Implemented by rbac.Service.
type ProjectPermissionChecker interface {
	CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error)
}

// UsageTracker records a project created or deleted against the owning
// organization's billing usage counters (ADR-0010) — tracking only, for
// now: a failure here never fails the create/delete it's attached to (no
// enforcement is wired yet; see billing.Service.CheckEntitlement, still
// uncalled by any module). Implemented by billing.Service.
type UsageTracker interface {
	IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error
}

// CeilingChecker reports whether candidateRoleID's permissions are a
// subset of (or equal to) ceilingRoleID's (ADR-0030). Implemented by
// rbac.Service.RoleWithinCeiling.
type CeilingChecker interface {
	RoleWithinCeiling(ctx context.Context, candidateRoleID, ceilingRoleID string) (bool, error)
}

// AssignableRole is a project-scope role a project membership can be set
// to — either a system role or one of the project's owning organization's
// custom project-scope roles. Mirrors enough of rbac.Role for a client to
// pre-filter a linked organization's ceiling (ADR-0030) before submitting,
// without this module importing rbac's types.
type AssignableRole struct {
	ID             string
	Name           string
	IsSystem       bool
	IsOwner        bool
	PermissionKeys []string
}

// RoleCatalog lists the project-scope roles assignable within
// organizationID (a project's owning organization — see
// Service.ListAssignableRoles). Implemented, via a small adapter in
// cmd/api/main.go, by rbac.Service.ListAssignableRoles.
type RoleCatalog interface {
	ListAssignableRoles(ctx context.Context, organizationID string) ([]AssignableRole, error)
}

// Repository persists projects, progress snapshots, organization links,
// and project memberships. Implemented by internal/projects/postgres.
type Repository interface {
	CreateProject(ctx context.Context, p Project) (Project, error)
	FindProjectByID(ctx context.Context, projectID string) (Project, error)
	// UpdateProject writes p over projectID's existing row, touching only
	// the columns fields marks true — see ProjectFields.
	UpdateProject(ctx context.Context, projectID string, p Project, fields ProjectFields) (Project, error)
	SoftDeleteProject(ctx context.Context, projectID string) error
	ListProjectsByOrganization(ctx context.Context, organizationID string) ([]Project, error)

	// ConfirmLocation is a narrow update — only latitude/longitude plus
	// the freshness/attribution pair — deliberately not routed through
	// UpdateProject's full-record-replace shape.
	ConfirmLocation(ctx context.Context, projectID string, latitude, longitude float64, recordedBy string) (Project, error)

	AddProgressSnapshot(ctx context.Context, s ProgressSnapshot) (ProgressSnapshot, error)
	ListProgressSnapshots(ctx context.Context, projectID string) ([]ProgressSnapshot, error)

	LinkOrganization(ctx context.Context, link OrganizationLink) (OrganizationLink, error)
	FindOrganizationLink(ctx context.Context, projectID, organizationID string) (OrganizationLink, error)
	FindOrganizationLinkByID(ctx context.Context, linkID string) (OrganizationLink, error)
	ListOrganizationLinks(ctx context.Context, projectID string) ([]OrganizationLink, error)
	DeactivateOrganizationLink(ctx context.Context, linkID string) error

	AddMembership(ctx context.Context, m Membership) (Membership, error)
	FindMembership(ctx context.Context, projectID, userID string) (Membership, error)

	// ListMemberProjectIDs returns every project userID has an active
	// membership on, across every organization — the sync module's
	// pull-scope (which projects a user may pull rows from), with no
	// per-project permission check of its own.
	ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error)
	ListMemberships(ctx context.Context, projectID string) ([]Membership, error)
	UpdateMembershipRole(ctx context.Context, projectID, userID, roleID string) error
	DeactivateMembership(ctx context.Context, projectID, userID, disabledBy string) error

	ListProjectCategories(ctx context.Context) ([]ProjectCategory, error)
	CreateProjectCategory(ctx context.Context, c ProjectCategory) (ProjectCategory, error)
	FindProjectCategoryByID(ctx context.Context, categoryID string) (ProjectCategory, error)
	DeleteProjectCategory(ctx context.Context, categoryID string) error
}

// PlatformAdminChecker gates project-category management (always
// platform-wide, never per-organization). Implemented by rbac.Service.
type PlatformAdminChecker interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}
