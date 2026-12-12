package observations

import "errors"

var (
	ErrObservationNotFound = errors.New("observation not found")
	ErrDocumentNotFound    = errors.New("document not found")
	ErrMediaAssetNotFound  = errors.New("media asset not found")

	ErrNotAMember       = errors.New("user is not a member of this project")
	ErrPermissionDenied = errors.New("permission denied")

	ErrInvalidOwnerType = errors.New("invalid media owner type")

	// ErrMediaNotPending means a confirm or document-creation call named a
	// media asset that's already available or orphaned.
	ErrMediaNotPending = errors.New("media asset is not pending upload")
)
