package tickets

import "time"

// Ticket is an organization's support request (schema predates any ADR
// on the subject — see plan.md's own note on the gap).
type Ticket struct {
	ID             string
	OrganizationID string
	Title          string
	IsClosed       bool
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Message is one post in a ticket's thread — either the requesting
// organization's own member, or a platform admin (Nodora support staff)
// responding, since rbac.CheckOrgPermission's platform-admin bypass
// (Phase 3) already lets a platform admin pass 'ticket.respond' on any
// organization's ticket with no extra wiring.
type Message struct {
	ID        string
	TicketID  string
	AuthorID  string
	Message   string
	CreatedAt time.Time
}

// OwnerTypeMessage matches media_assets.owner_type's 'ticket_message'
// value (the schema already anticipated this — see
// observations.MediaAsset's own comment).
const OwnerTypeMessage = "ticket_message"

// Attachment statuses, matching media_assets.status.
const (
	AttachmentStatusPending   = "pending"
	AttachmentStatusAvailable = "available"
)

// Attachment is tickets' own plain view of a media asset attached to a
// message — tickets doesn't import observations' concrete MediaAsset
// type (ADR-0016); the MediaAttacher adapter in cmd/api/main.go converts.
type Attachment struct {
	ID         string
	OwnerID    string
	StorageKey string
	MimeType   string
	SizeBytes  int64
	Status     string
}
