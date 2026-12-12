package observations

import "context"

// ProjectMembershipChecker is the read gate: any active project member,
// regardless of role, can list/view observations, documents, and media.
// Implemented by projects.Service.IsProjectMember.
type ProjectMembershipChecker interface {
	IsProjectMember(ctx context.Context, userID, projectID string) (bool, error)
}

// ProjectPermissionChecker gates every mutating action. Implemented by
// rbac.Service.
type ProjectPermissionChecker interface {
	CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error)
}

// Storage issues presigned upload/download URLs against DigitalOcean
// Spaces (ADR-0008). Implemented by platform/storage.Client.
type Storage interface {
	PresignUpload(ctx context.Context, key, contentType string) (string, error)
	PresignDownload(ctx context.Context, key string) (string, error)
}

// Repository persists observations, documents, and media assets.
// Implemented by internal/observations/postgres.
type Repository interface {
	CreateObservation(ctx context.Context, o Observation) (Observation, error)
	FindObservationByID(ctx context.Context, observationID string) (Observation, error)
	ListObservationsByProject(ctx context.Context, projectID string) ([]Observation, error)
	UpdateObservation(ctx context.Context, observationID string, o Observation) (Observation, error)
	HideObservation(ctx context.Context, observationID string) error

	CreateMediaAsset(ctx context.Context, m MediaAsset) (MediaAsset, error)
	FindMediaAssetByID(ctx context.Context, mediaAssetID string) (MediaAsset, error)
	ListMediaAssetsByOwner(ctx context.Context, ownerType, ownerID string) ([]MediaAsset, error)
	MarkMediaAssetAvailable(ctx context.Context, mediaAssetID string) error

	CreateDocumentWithMedia(ctx context.Context, d Document, m MediaAsset) (Document, error)
	FindDocumentByID(ctx context.Context, documentID string) (Document, error)
	ListDocumentsByProject(ctx context.Context, projectID string) ([]Document, error)
}
