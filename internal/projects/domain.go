package projects

import "time"

// Project mirrors the projects table. Address is kept as a raw JSON
// passthrough: no ADR or data/model.md entry defines its shape beyond
// "address (jsonb)", so this module doesn't invent one — it stores and
// returns whatever JSON object the client sends.
type Project struct {
	ID               string
	OrganizationID   string
	Name             string
	Address          []byte
	Latitude         *float64
	Longitude        *float64
	InvestmentAmount *float64
	SurfaceArea      *float64
	StartedAt        *time.Time
	FinishedAt       *time.Time
	IsFinished       bool
	// LocationRecordedAt/LocationRecordedBy are set only by
	// Service.ConfirmLocation (never by the generic CreateProject/
	// UpdateProject path) — they're the freshness/attribution pair that
	// makes Latitude/Longitude trustworthy: an admin can tell *when* and
	// *by whom* a location was confirmed, not just see two numbers.
	LocationRecordedAt *time.Time
	LocationRecordedBy *string
	// CategoryID is nullable (platform-wide project_categories, ADR
	// pending) — nil means uncategorized.
	CategoryID *string
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// ProjectFields marks which of a Project's optional fields a
// Service.UpdateProject call should actually write. A field left false
// keeps its current database value untouched — so updating just the name,
// say, can never silently wipe an address, investment amount, or date set
// by another client (PATCH /projects/{id} replaces by column, not by
// whole record). Name and IsFinished have no "leave unchanged" state on
// this endpoint: they're always written.
type ProjectFields struct {
	Address          bool
	Latitude         bool
	Longitude        bool
	InvestmentAmount bool
	SurfaceArea      bool
	StartedAt        bool
	FinishedAt       bool
	CategoryID       bool
}

// ProjectCategory is a platform-wide, platform-admin-managed label
// ("Construction", "Mining", ...) a project can be tagged with — kept in
// its own table rather than a CHECK constraint so admins can add or
// remove entries without a migration.
type ProjectCategory struct {
	ID        string
	Label     string
	SortOrder int
	CreatedAt time.Time
}

type ProgressSnapshot struct {
	ID         string
	ProjectID  string
	RecordedOn time.Time
	Percent    int
}

// OrganizationLink is one external organization's link to a project
// (project_organizations). CeilingRoleID bounds that organization's
// members' project roles by permission subset (ADR-0030).
type OrganizationLink struct {
	ID               string
	ProjectID        string
	OrganizationID   string
	OrganizationType string
	CeilingRoleID    string
	AssignedBy       string
	IsActive         bool
	CreatedAt        time.Time
}

// Membership is a user's role on a project (project_memberships).
// OrganizationLinkID is empty when the member belongs to the project's own
// owning organization; otherwise it names the OrganizationLink through
// which they joined, and RoleID must stay within that link's ceiling
// (ADR-0030).
type Membership struct {
	ID                 string
	ProjectID          string
	UserID             string
	UserEmail          string
	UserName           string
	OrganizationID     string
	OrganizationLinkID string
	RoleID             string
	RoleName           string
	IsActive           bool
	CreatedAt          time.Time
}
