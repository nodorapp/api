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

// Observation source, matching the observations.created_from CHECK
// constraint — which client created the observation itself, mirroring
// MediaAsset.UploadedFrom. A mobile observation is expected to carry
// real latitude/longitude; a web one generally won't, having no GPS to
// read — together with CreatedFrom, that's the evidence an org/project
// admin has that field work actually happened on site.
const (
	CreatedFromMobile = "mobile"
	CreatedFromWeb    = "web"
)

// Observation is a field note or photo report on a project.
type Observation struct {
	ID               string
	ProjectID        string
	SequenceNumber   int
	Kind             string
	Comment          string
	ClassificationID *string
	Latitude         *float64
	Longitude        *float64
	Status           string
	IsHidden         bool
	CreatedFrom      string
	CreatedBy        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ObservationClassification is one level on an observation severity
// scale (e.g. Minor, Major, Critical). OrganizationID nil means the
// platform-wide default list every organization sees until, on a paid
// plan, it defines its own (ADR-0010's plan_features gates that at the
// service layer) — the same organization_id-nullable convention
// checklist_templates' master/is_master split already uses.
type ObservationClassification struct {
	ID             string
	OrganizationID *string
	Label          string
	SortOrder      int
	CreatedAt      time.Time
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
