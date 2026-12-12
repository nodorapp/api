package observations

import "time"

// Observation kinds, matching the observations.kind CHECK constraint.
const (
	KindPhotoReport = "photo_report"
	KindFieldNote   = "field_note"
)

// Observation statuses, matching the observations.status CHECK constraint.
const (
	StatusOpen   = "open"
	StatusClosed = "closed"
)

// Observation is a field note or photo report on a project.
type Observation struct {
	ID             string
	ProjectID      string
	SequenceNumber int
	Kind           string
	Comment        string
	Classification *int
	Latitude       *float64
	Longitude      *float64
	Status         string
	IsHidden       bool
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Document categories, matching the documents.category CHECK constraint.
const (
	CategoryGeneral        = "general"
	CategoryLegal          = "legal"
	CategoryTechnical      = "technical"
	CategoryAdministrative = "administrative"
	CategoryOther          = "other"
)

// Document is a premium per-project file (e.g. a permit, a contract).
type Document struct {
	ID           string
	ProjectID    string
	Title        string
	Category     string
	MediaAssetID string
	CreatedBy    string
	CreatedAt    time.Time
}

// MediaAsset owner types, matching the media_assets.owner_type CHECK
// constraint. Postgres can't enforce a polymorphic FK across these three
// tables, so this module validates ownership itself (see the migration's
// own comment on media_assets).
const (
	OwnerTypeObservation   = "observation"
	OwnerTypeDocument      = "document"
	OwnerTypeTicketMessage = "ticket_message"
)

// MediaAsset statuses, matching the media_assets.status CHECK constraint.
const (
	MediaStatusPending   = "pending"
	MediaStatusAvailable = "available"
	MediaStatusOrphaned  = "orphaned"
)

// MediaAsset is a binary file stored in DigitalOcean Spaces (ADR-0008),
// polymorphically attached to an observation, a document, or (in a future
// module) a ticket message.
type MediaAsset struct {
	ID             string
	OwnerType      string
	OwnerID        string
	StorageKey     string
	MimeType       string
	SizeBytes      int64
	Checksum       string
	Latitude       *float64
	Longitude      *float64
	Comment        string
	SequenceNumber *int
	Status         string
	UploadedFrom   string
	CreatedBy      string
	CreatedAt      time.Time
}
