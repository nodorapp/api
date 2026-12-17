package observations

import (
	"context"
	"encoding/json"
)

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

// ProjectLookup resolves a project's owning organization, so a media
// upload's usage can be tracked against the right organization's billing
// counters. Implemented by projects.Service.
type ProjectLookup interface {
	FindProjectOrganizationID(ctx context.Context, projectID string) (string, error)
}

// UsageTracker records a confirmed photo upload against the owning
// organization's billing usage counters (ADR-0010) — tracking only, for
// now: a failure here never fails the upload confirmation it's attached
// to (no enforcement is wired yet; see billing.Service.CheckEntitlement,
// still uncalled by any module). Implemented by billing.Service.
type UsageTracker interface {
	IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error
}

// OrgMembershipChecker is the read gate for listing an organization's
// visible observation classifications. Implemented by
// organizations.Service.
type OrgMembershipChecker interface {
	IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error)
}

// OrgPermissionChecker gates managing an organization's own observation
// classifications ('observation_classification.manage'). Implemented by
// rbac.Service.
type OrgPermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// PlatformAdminChecker gates the platform-wide default classification
// list (organization_id IS NULL): it belongs to the platform, not any
// one organization, so there's no organization to check a permission
// against. Implemented by rbac.Service.
type PlatformAdminChecker interface {
	IsPlatformAdmin(ctx context.Context, userID string) (bool, error)
}

// PlanFeatureChecker gates custom observation classifications on
// ADR-0010's generic plan_features mechanism. Implemented by
// billing.Service.
type PlanFeatureChecker interface {
	HasFeature(ctx context.Context, organizationID, featureKey string) (value json.RawMessage, found bool, err error)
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

	CreateClassification(ctx context.Context, c ObservationClassification) (ObservationClassification, error)
	FindClassificationByID(ctx context.Context, classificationID string) (ObservationClassification, error)
	// ListClassificationsByOrg returns organizationID's own classification
	// list, empty if it hasn't defined one.
	ListClassificationsByOrg(ctx context.Context, organizationID string) ([]ObservationClassification, error)
	ListPlatformClassifications(ctx context.Context) ([]ObservationClassification, error)
	DeleteClassification(ctx context.Context, classificationID string) error
}
