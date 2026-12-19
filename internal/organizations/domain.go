package organizations

import "time"

// Settings is kept as a raw JSON passthrough, the same way
// projects.Project keeps Address (ADR-0016: nothing below the HTTP layer
// needs to know its shape) — see organizations/http/handlers.go's own
// organizationSettings for the concrete fields currently defined
// (branding applied to this organization's emails, and defaults a new
// member lands on before setting their own preference).
type Organization struct {
	ID               string
	Name             string
	TaxID            string
	StripeCustomerID string
	Settings         []byte
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Membership is a user's role within one organization (org_memberships).
type Membership struct {
	ID             string
	OrganizationID string
	UserID         string
	UserEmail      string
	UserName       string
	RoleID         string
	RoleName       string
	IsOwner        bool
	InvitedBy      string
	CreatedAt      time.Time
}

type UserProfile struct {
	ID                    string
	Email                 string
	DisplayName           string
	Phone                 string
	AvatarURL             string
	CurrentOrganizationID string
	// Timezone is an IANA zone name (e.g. "America/Mexico_City") the user
	// picked to view date/times in (ADR-0041) — "" means unset, and a
	// client falls back to its own browser/OS zone.
	Timezone string
	// IsPlatformAdmin is purely a client-side UX signal (show/hide the
	// platform-admin nav) — every actual platform-admin action is still
	// re-checked server-side on its own request.
	IsPlatformAdmin bool
}

// ProjectScope is one project-level role grant bundled into an invite
// (invites.project_scopes). Not documented beyond its column existing in
// the schema (no ADR or model.md entry defines its shape) — this is the
// minimal shape that lets an invite grant project access in the same step
// as organization access, the plainest reading of "project_scopes".
type ProjectScope struct {
	ProjectID string
	RoleID    string
}

// Invite is a pending or resolved invitation to join an organization.
type Invite struct {
	ID             string
	OrganizationID string
	Email          string
	RoleID         string
	ProjectScopes  []ProjectScope
	SenderID       string
	Token          string
	ExpiresAt      time.Time
	AcceptedAt     *time.Time
	CreatedAt      time.Time
}
