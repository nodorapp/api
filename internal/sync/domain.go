package sync

import (
	"encoding/json"
)

// Entity types a mutation or a pulled row can be. These are exactly
// the project-scoped aggregates a field crew can create or edit fully
// offline (ADR-0003); checklist templates, media bytes, and minute
// signing are deliberately out of scope here — see plan.md's Phase 8
// evidence for why.
const (
	EntityTypeProject           = "project"
	EntityTypeObservation       = "observation"
	EntityTypeDocument          = "document"
	EntityTypeChecklist         = "checklist"
	EntityTypeChecklistItemFill = "checklist_item_fill"
	EntityTypeChecklistFinish   = "checklist_finish"
	EntityTypeMinute            = "minute"

	// EntityTypeProjectLocationConfirm is push-only — it updates the
	// existing project row (own sync_seq trigger bumps for free), never
	// pulled as its own row.
	EntityTypeProjectLocationConfirm = "project_location_confirm"
	// EntityTypeProjectProgressSnapshot is both pushed and pulled: unlike
	// checklist_item_fill, a snapshot can't ride along embedded in its
	// parent's pull payload (see Pull's own doc comment in
	// internal/sync/postgres/repository.go) — it needs its own flat,
	// independently-pulled row so a snapshot logged on one device reaches
	// every other device with access to the project.
	EntityTypeProjectProgressSnapshot = "project_progress_snapshot"
)

// Mutation statuses in PushResult.
const (
	MutationStatusProcessed = "processed"
	MutationStatusFailed    = "failed"
)

// Sync session statuses, matching sync_sessions.status's CHECK
// constraint.
const (
	SessionStatusProcessing = "processing"
	SessionStatusCompleted  = "completed"
	SessionStatusPartial    = "partial"
	SessionStatusFailed     = "failed"
)

// Mutation is one entry of a push batch. ClientUUID is the id the
// client already assigned locally (e.g. a project created entirely
// offline, before any server round trip) — for a "create" mutation the
// server's own assigned id is mapped back to it in the matching
// MutationResult, so the client can reconcile its local rows.
// IdempotencyKey is independent of ClientUUID: it dedupes a retried
// push of the exact same mutation attempt (ADR-0003), regardless of
// whether the entity itself was already created under a different id.
type Mutation struct {
	ClientUUID     string          `json:"client_uuid"`
	EntityType     string          `json:"entity_type"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        json.RawMessage `json:"payload"`
}

type MutationResult struct {
	ClientUUID string `json:"client_uuid"`
	EntityType string `json:"entity_type"`
	ServerID   string `json:"server_id,omitempty"`
	UploadURL  string `json:"upload_url,omitempty"` // set only for a "document" mutation
	// Items is set only for a "checklist" mutation: the items the server
	// seeded from the template, so a checklist created fully offline can
	// still queue "checklist_item_fill" mutations against them — without
	// this, the client would have no way to learn their ids at all, since
	// FillChecklistItem's ItemID (unlike every other entity reference in
	// this protocol) is never resolved through ClientUUID mapping.
	Items  []ChecklistItemResult `json:"items,omitempty"`
	Status string                `json:"status"`
	Error  string                `json:"error,omitempty"`
}

// ChecklistItemResult is one item seeded when a checklist is created from
// a template — enough for the client to fill it (its id) and to display
// it (its concept) without needing the template itself cached locally.
type ChecklistItemResult struct {
	ID                      string `json:"id"`
	ChecklistTemplateItemID string `json:"checklist_template_item_id,omitempty"`
	Concept                 string `json:"concept"`
}

type PushResult struct {
	SyncSessionID string           `json:"sync_session_id"`
	Status        string           `json:"status"`
	Results       []MutationResult `json:"results"`
}

// PointInput and ParticipantInput mirror minutes.PointInput and
// minutes.Participant field-for-field — duplicated rather than
// imported, so this module depends only on its own ports, never on
// another module's concrete types (ADR-0016).
type PointInput struct {
	Point      string `json:"point"`
	Conclusion string `json:"conclusion"`
}

type ParticipantInput struct {
	UserID         string `json:"user_id"`
	OrganizationID string `json:"organization_id"`
}

// Entity is one row of a pull page: a whole aggregate (its own fields
// plus, where relevant, its children embedded in Payload), tagged with
// the server's monotonic SyncSeq — the client's next cursor is simply
// the highest SyncSeq it has seen.
type Entity struct {
	EntityType string          `json:"entity_type"`
	ID         string          `json:"id"`
	SyncSeq    int64           `json:"sync_seq"`
	Payload    json.RawMessage `json:"payload"`
}

type PullPage struct {
	Entities   []Entity `json:"entities"`
	NextCursor int64    `json:"next_cursor"`
}
