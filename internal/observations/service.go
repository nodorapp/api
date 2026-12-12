package observations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/nodorapp/api/internal/platform/idgen"
)

// Service is the observations module's domain core (ADR-0016):
// observations (field notes/photo reports), premium documents, and the
// media assets backing both, stored in DigitalOcean Spaces (ADR-0008). It
// depends only on Repository and the checking/storage ports, never on a
// concrete adapter.
//
// Permission mapping: the catalog (ADR-0025) has exactly two observation
// permissions and one document permission, so every mutating action maps
// onto one of those three — there's no separate "update" permission for
// either entity:
//   - 'observation.create' gates creating an observation, editing one
//     (comment/classification/location/status), and attaching or
//     confirming its media — all of it is "contributing field content".
//   - 'observation.delete' gates hiding an observation (is_hidden=true):
//     the table has no deleted_at column, so "delete" here means hide,
//     not a row removal.
//   - 'document.upload' gates the whole document lifecycle: creating it,
//     and confirming its upload. There's no document.delete/update in
//     the catalog, so this phase doesn't expose either — a real gap if a
//     later phase needs them, left for that phase to add (ADR-0025's own
//     "fill in the catalog as the backend defines endpoints" pattern).
type Service struct {
	repo    Repository
	members ProjectMembershipChecker
	perms   ProjectPermissionChecker
	storage Storage
}

func NewService(repo Repository, members ProjectMembershipChecker, perms ProjectPermissionChecker, storage Storage) *Service {
	return &Service{repo: repo, members: members, perms: perms, storage: storage}
}

func (s *Service) CreateObservation(ctx context.Context, userID, projectID, kind, comment string, classification *int, latitude, longitude *float64) (Observation, error) {
	if err := s.requirePermission(ctx, userID, projectID, "observation.create"); err != nil {
		return Observation{}, err
	}
	return s.repo.CreateObservation(ctx, Observation{
		ProjectID: projectID, Kind: kind, Comment: comment, Classification: classification,
		Latitude: latitude, Longitude: longitude, Status: StatusOpen, CreatedBy: userID,
	})
}

func (s *Service) GetObservation(ctx context.Context, userID, observationID string) (Observation, error) {
	observation, err := s.repo.FindObservationByID(ctx, observationID)
	if err != nil {
		return Observation{}, err
	}
	if err := s.requireMembership(ctx, userID, observation.ProjectID); err != nil {
		return Observation{}, err
	}
	return observation, nil
}

func (s *Service) ListObservations(ctx context.Context, userID, projectID string) ([]Observation, error) {
	if err := s.requireMembership(ctx, userID, projectID); err != nil {
		return nil, err
	}
	return s.repo.ListObservationsByProject(ctx, projectID)
}

func (s *Service) UpdateObservation(ctx context.Context, userID, observationID, comment, status string, classification *int, latitude, longitude *float64) (Observation, error) {
	existing, err := s.repo.FindObservationByID(ctx, observationID)
	if err != nil {
		return Observation{}, err
	}
	if err := s.requirePermission(ctx, userID, existing.ProjectID, "observation.create"); err != nil {
		return Observation{}, err
	}

	existing.Comment, existing.Status, existing.Classification = comment, status, classification
	existing.Latitude, existing.Longitude = latitude, longitude
	return s.repo.UpdateObservation(ctx, observationID, existing)
}

func (s *Service) HideObservation(ctx context.Context, userID, observationID string) error {
	existing, err := s.repo.FindObservationByID(ctx, observationID)
	if err != nil {
		return err
	}
	if err := s.requirePermission(ctx, userID, existing.ProjectID, "observation.delete"); err != nil {
		return err
	}
	return s.repo.HideObservation(ctx, observationID)
}

// RequestObservationMediaUpload creates a pending media asset attached to
// an existing observation and returns a presigned URL the client uploads
// its bytes to directly. uploadedFrom should be "mobile" or "web"; an
// empty value defaults to "mobile" (the schema's own default).
func (s *Service) RequestObservationMediaUpload(ctx context.Context, userID, observationID, mimeType string, sizeBytes int64, uploadedFrom, comment string, latitude, longitude *float64) (MediaAsset, string, error) {
	observation, err := s.repo.FindObservationByID(ctx, observationID)
	if err != nil {
		return MediaAsset{}, "", err
	}
	if err := s.requirePermission(ctx, userID, observation.ProjectID, "observation.create"); err != nil {
		return MediaAsset{}, "", err
	}
	if uploadedFrom == "" {
		uploadedFrom = "mobile"
	}

	key, err := storageKey("projects", observation.ProjectID, "observations", observationID)
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("generating storage key: %w", err)
	}

	asset, err := s.repo.CreateMediaAsset(ctx, MediaAsset{
		OwnerType: OwnerTypeObservation, OwnerID: observationID, StorageKey: key,
		MimeType: mimeType, SizeBytes: sizeBytes, Comment: comment,
		Latitude: latitude, Longitude: longitude, Status: MediaStatusPending,
		UploadedFrom: uploadedFrom, CreatedBy: userID,
	})
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("creating media asset: %w", err)
	}

	url, err := s.storage.PresignUpload(ctx, key, mimeType)
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("presigning upload: %w", err)
	}
	return asset, url, nil
}

func (s *Service) ConfirmObservationMediaUpload(ctx context.Context, userID, mediaAssetID string) (MediaAsset, error) {
	asset, err := s.repo.FindMediaAssetByID(ctx, mediaAssetID)
	if err != nil {
		return MediaAsset{}, err
	}
	if asset.OwnerType != OwnerTypeObservation {
		return MediaAsset{}, ErrInvalidOwnerType
	}
	if asset.Status != MediaStatusPending {
		return MediaAsset{}, ErrMediaNotPending
	}

	observation, err := s.repo.FindObservationByID(ctx, asset.OwnerID)
	if err != nil {
		return MediaAsset{}, err
	}
	if err := s.requirePermission(ctx, userID, observation.ProjectID, "observation.create"); err != nil {
		return MediaAsset{}, err
	}

	if err := s.repo.MarkMediaAssetAvailable(ctx, mediaAssetID); err != nil {
		return MediaAsset{}, err
	}
	asset.Status = MediaStatusAvailable
	return asset, nil
}

func (s *Service) ListObservationMedia(ctx context.Context, userID, observationID string) ([]MediaAsset, error) {
	observation, err := s.repo.FindObservationByID(ctx, observationID)
	if err != nil {
		return nil, err
	}
	if err := s.requireMembership(ctx, userID, observation.ProjectID); err != nil {
		return nil, err
	}
	return s.repo.ListMediaAssetsByOwner(ctx, OwnerTypeObservation, observationID)
}

// CreateDocument creates the document and its (pending) backing media
// asset together — documents.media_asset_id is NOT NULL, so the media
// asset has to exist before the document row can — and returns a
// presigned URL for the client to upload the file's bytes to. The
// document isn't usable (ConfirmDocumentUpload hasn't been called yet)
// until the upload actually completes.
func (s *Service) CreateDocument(ctx context.Context, userID, projectID, title, category, mimeType string, sizeBytes int64) (Document, string, error) {
	if err := s.requirePermission(ctx, userID, projectID, "document.upload"); err != nil {
		return Document{}, "", err
	}

	documentID, err := idgen.NewV4()
	if err != nil {
		return Document{}, "", fmt.Errorf("generating document id: %w", err)
	}

	key, err := storageKey("projects", projectID, "documents", documentID)
	if err != nil {
		return Document{}, "", fmt.Errorf("generating storage key: %w", err)
	}

	doc, err := s.repo.CreateDocumentWithMedia(ctx,
		Document{ID: documentID, ProjectID: projectID, Title: title, Category: category, CreatedBy: userID},
		MediaAsset{
			OwnerType: OwnerTypeDocument, OwnerID: documentID, StorageKey: key,
			MimeType: mimeType, SizeBytes: sizeBytes, Status: MediaStatusPending,
			UploadedFrom: "web", CreatedBy: userID,
		},
	)
	if err != nil {
		return Document{}, "", fmt.Errorf("creating document: %w", err)
	}

	url, err := s.storage.PresignUpload(ctx, key, mimeType)
	if err != nil {
		return Document{}, "", fmt.Errorf("presigning upload: %w", err)
	}
	return doc, url, nil
}

func (s *Service) ConfirmDocumentUpload(ctx context.Context, userID, documentID string) (Document, error) {
	doc, err := s.repo.FindDocumentByID(ctx, documentID)
	if err != nil {
		return Document{}, err
	}
	if err := s.requirePermission(ctx, userID, doc.ProjectID, "document.upload"); err != nil {
		return Document{}, err
	}
	if err := s.repo.MarkMediaAssetAvailable(ctx, doc.MediaAssetID); err != nil {
		return Document{}, err
	}
	return doc, nil
}

func (s *Service) GetDocument(ctx context.Context, userID, documentID string) (Document, error) {
	doc, err := s.repo.FindDocumentByID(ctx, documentID)
	if err != nil {
		return Document{}, err
	}
	if err := s.requireMembership(ctx, userID, doc.ProjectID); err != nil {
		return Document{}, err
	}
	return doc, nil
}

func (s *Service) ListDocuments(ctx context.Context, userID, projectID string) ([]Document, error) {
	if err := s.requireMembership(ctx, userID, projectID); err != nil {
		return nil, err
	}
	return s.repo.ListDocumentsByProject(ctx, projectID)
}

// DownloadURL returns a presigned GET URL for an available media asset.
func (s *Service) DownloadURL(ctx context.Context, mediaAssetID string) (string, error) {
	asset, err := s.repo.FindMediaAssetByID(ctx, mediaAssetID)
	if err != nil {
		return "", err
	}
	if asset.Status != MediaStatusAvailable {
		return "", ErrMediaNotPending
	}
	return s.storage.PresignDownload(ctx, asset.StorageKey)
}

// RequestMediaUpload, ConfirmMediaUpload, and ListMediaByOwner are the
// owner-type-agnostic primitives behind RequestObservationMediaUpload/
// ConfirmObservationMediaUpload/ListObservationMedia above, exposed as a
// capability other modules can call (the same "capability, not an
// auto-enforced rule" boundary billing.IncrementUsage drew in Phase 7):
// media_assets.owner_type already anticipates 'ticket_message' (see
// domain.go), so the tickets module (Phase 9) attaches files to a ticket
// message through these, after doing its own 'ticket.respond'
// permission check — unlike the observation-specific methods above,
// these three trust the caller and don't re-check permission themselves.
func (s *Service) RequestMediaUpload(ctx context.Context, userID, ownerType, ownerID string, keySegments []string, mimeType string, sizeBytes int64, uploadedFrom, comment string) (MediaAsset, string, error) {
	if uploadedFrom == "" {
		uploadedFrom = "mobile"
	}
	key, err := storageKey(keySegments...)
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("generating storage key: %w", err)
	}
	asset, err := s.repo.CreateMediaAsset(ctx, MediaAsset{
		OwnerType: ownerType, OwnerID: ownerID, StorageKey: key,
		MimeType: mimeType, SizeBytes: sizeBytes, Comment: comment,
		Status: MediaStatusPending, UploadedFrom: uploadedFrom, CreatedBy: userID,
	})
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("creating media asset: %w", err)
	}
	url, err := s.storage.PresignUpload(ctx, key, mimeType)
	if err != nil {
		return MediaAsset{}, "", fmt.Errorf("presigning upload: %w", err)
	}
	return asset, url, nil
}

func (s *Service) ConfirmMediaUpload(ctx context.Context, mediaAssetID, ownerType string) (MediaAsset, error) {
	asset, err := s.repo.FindMediaAssetByID(ctx, mediaAssetID)
	if err != nil {
		return MediaAsset{}, err
	}
	if asset.OwnerType != ownerType {
		return MediaAsset{}, ErrInvalidOwnerType
	}
	if asset.Status != MediaStatusPending {
		return MediaAsset{}, ErrMediaNotPending
	}
	if err := s.repo.MarkMediaAssetAvailable(ctx, mediaAssetID); err != nil {
		return MediaAsset{}, err
	}
	asset.Status = MediaStatusAvailable
	return asset, nil
}

func (s *Service) ListMediaByOwner(ctx context.Context, ownerType, ownerID string) ([]MediaAsset, error) {
	return s.repo.ListMediaAssetsByOwner(ctx, ownerType, ownerID)
}

func (s *Service) requireMembership(ctx context.Context, userID, projectID string) error {
	isMember, err := s.members.IsProjectMember(ctx, userID, projectID)
	if err != nil {
		return fmt.Errorf("checking membership: %w", err)
	}
	if !isMember {
		return ErrNotAMember
	}
	return nil
}

func (s *Service) requirePermission(ctx context.Context, userID, projectID, permissionKey string) error {
	allowed, err := s.perms.CheckProjectPermission(ctx, userID, projectID, permissionKey)
	if err != nil {
		return fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return ErrPermissionDenied
	}
	return nil
}

// storageKey builds a Spaces object key from path segments plus a random
// component, so two uploads never collide. No ADR defines a naming
// convention for these keys; this is a reasonable, readable default.
func storageKey(segments ...string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	key := ""
	for _, s := range segments {
		key += s + "/"
	}
	return key + hex.EncodeToString(b), nil
}
