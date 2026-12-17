package sync

import "context"

// ProjectCreator, ObservationCreator, DocumentCreator, ChecklistCreator,
// and MinuteCreator each wrap exactly the existing Service method a
// push mutation dispatches into — plain types only, so this module
// never imports another module's concrete domain types (ADR-0016).
// Implemented in cmd/api/main.go by small adapters over
// projects.Service, observations.Service, checklists.Service, and
// minutes.Service, the same pattern main.go already uses for
// firebaseVerifierAdapter.
type ProjectCreator interface {
	CreateProject(ctx context.Context, userID, organizationID, name string, address []byte, latitude, longitude, investmentAmount, surfaceArea *float64) (id string, err error)
	// ConfirmProjectLocation and LogProjectProgress are the push-side
	// entry points for EntityTypeProjectLocationConfirm /
	// EntityTypeProjectProgressSnapshot.
	ConfirmProjectLocation(ctx context.Context, userID, projectID string, latitude, longitude float64) error
	LogProjectProgress(ctx context.Context, userID, projectID, recordedOn string, percent int) (id string, err error)
}

type ObservationCreator interface {
	CreateObservation(ctx context.Context, userID, projectID, kind, comment string, classificationID *string, latitude, longitude *float64, createdFrom string) (id string, err error)
}

type DocumentCreator interface {
	CreateDocument(ctx context.Context, userID, projectID, title, category, mimeType string, sizeBytes int64) (id, uploadURL string, err error)
}

type ChecklistCreator interface {
	CreateChecklist(ctx context.Context, userID, projectID, templateID, location string) (id string, items []ChecklistItemResult, err error)
	FillChecklistItem(ctx context.Context, userID, checklistID, itemID string, passes *bool, comment string) error
	FinishChecklist(ctx context.Context, userID, checklistID string) error
}

type MinuteCreator interface {
	CreateMinute(ctx context.Context, userID, projectID, topic string, points []PointInput, participants []ParticipantInput) (id string, err error)
}

// ProjectScope lists the project ids a user can pull from — their
// active project_memberships. Implemented by projects.Service.
type ProjectScope interface {
	ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error)
}

// Repository persists push idempotency (sync_mutations) and sync
// sessions, and serves the pull feed. Implemented by
// internal/sync/postgres.
type Repository interface {
	// FindMutation looks up an already-applied push mutation by
	// (userID, idempotencyKey). found is false if this exact attempt
	// hasn't been seen before.
	FindMutation(ctx context.Context, userID, idempotencyKey string) (serverID string, found bool, err error)
	RecordMutation(ctx context.Context, userID, idempotencyKey, entityType, serverID string) error

	CreateSyncSession(ctx context.Context, userID string, manifest []byte) (sessionID string, err error)
	CompleteSyncSession(ctx context.Context, sessionID, status string, processedUUIDs, failedUUIDs []string) error

	// Pull returns every row across the pullable aggregates
	// (projects, observations, documents, checklists, minutes) with
	// sync_seq > cursor, restricted to projectIDs, oldest first, up to
	// limit rows.
	Pull(ctx context.Context, projectIDs []string, cursor int64, limit int) (PullPage, error)
}
