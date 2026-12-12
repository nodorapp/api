package tickets

import "context"

// OrgMembershipChecker is the read gate: any active organization member
// can view its own tickets. Implemented by organizations.Service.
type OrgMembershipChecker interface {
	IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error)
}

// OrgPermissionChecker gates creating, responding to, and closing a
// ticket. Implemented by rbac.Service — whose CheckOrgPermission already
// lets a platform admin (Nodora support staff) through on any
// organization's ticket.
type OrgPermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// PlatformAdminChecker extends the read gate to Nodora support staff:
// OrgMembershipChecker alone has no platform-admin bypass anywhere in
// this codebase (IsOrgMember/IsProjectMember are both plain membership
// lookups), but tickets specifically exist for a platform admin to read
// and respond to, so the read gate checks this too, alongside
// membership. Implemented by rbac.Service.
type PlatformAdminChecker interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}

// MediaAttacher lets a ticket message carry file attachments without
// tickets owning media_assets persistence itself — observations.Service
// already does (see its own domain.go comment on media_assets'
// polymorphic owner_type). tickets does its own 'ticket.respond' check
// before calling any of these; none of them re-check permission.
// Implemented by an adapter over observations.Service in cmd/api/main.go.
type MediaAttacher interface {
	RequestMediaUpload(ctx context.Context, userID, ownerType, ownerID string, keySegments []string, mimeType string, sizeBytes int64, uploadedFrom, comment string) (Attachment, string, error)
	ConfirmMediaUpload(ctx context.Context, mediaAssetID, ownerType string) (Attachment, error)
	ListMediaByOwner(ctx context.Context, ownerType, ownerID string) ([]Attachment, error)
	DownloadURL(ctx context.Context, mediaAssetID string) (string, error)
}

// Repository persists tickets and their messages. Implemented by
// internal/tickets/postgres.
type Repository interface {
	CreateTicket(ctx context.Context, t Ticket) (Ticket, error)
	FindTicketByID(ctx context.Context, ticketID string) (Ticket, error)
	ListTicketsByOrganization(ctx context.Context, organizationID string) ([]Ticket, error)
	CloseTicket(ctx context.Context, ticketID string) error

	CreateMessage(ctx context.Context, m Message) (Message, error)
	FindMessageByID(ctx context.Context, messageID string) (Message, error)
	ListMessagesByTicket(ctx context.Context, ticketID string) ([]Message, error)
}
