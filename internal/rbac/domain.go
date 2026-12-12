package rbac

import "time"

// Scope matches the Postgres CHECK on permissions.scope and roles.scope
// (ADR-0025): a permission or role applies either within an organization
// or within a single project.
type Scope string

const (
	ScopeOrganization Scope = "organization"
	ScopeProject      Scope = "project"
)

// Permission is one entry of the fixed, migration-versioned catalog
// (ADR-0025). Never created or edited through the API.
type Permission struct {
	ID          int
	Key         string
	Scope       Scope
	Description string
}

// Role groups permissions via RolePermissions. OrganizationID is empty for
// a system role (available to every organization); non-empty identifies
// the organization that owns this custom role. IsOwner roles bypass the
// permission catalog entirely and always carry every permission in Scope
// (ADR-0025) — the organization is never left without a role that has full
// control.
type Role struct {
	ID             string
	OrganizationID string
	Scope          Scope
	Name           string
	IsSystem       bool
	IsOwner        bool
	PermissionKeys []string
	CreatedAt      time.Time
}
