package observations

import "errors"

var (
	ErrObservationNotFound    = errors.New("observation not found")
	ErrDocumentNotFound       = errors.New("document not found")
	ErrMediaAssetNotFound     = errors.New("media asset not found")
	ErrClassificationNotFound = errors.New("observation classification not found")

	ErrNotAMember       = errors.New("user is not a member of this project")
	ErrNotAnOrgMember   = errors.New("user is not a member of this organization")
	ErrPermissionDenied = errors.New("permission denied")

	ErrInvalidOwnerType = errors.New("invalid media owner type")

	// ErrMediaNotPending means a confirm or document-creation call named a
	// media asset that's already available or orphaned.
	ErrMediaNotPending = errors.New("media asset is not pending upload")

	// ErrCustomClassificationsNotAvailable means an organization tried to
	// manage its own observation classifications without the
	// custom_observation_classifications plan feature (ADR-0010) —
	// a Pro-plan capability.
	ErrCustomClassificationsNotAvailable = errors.New("custom observation classifications are not available on this plan")

	// ErrClassificationInUse means a classification can't be deleted
	// because at least one observation still references it.
	ErrClassificationInUse = errors.New("observation classification is still in use by at least one observation")
)
