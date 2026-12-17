package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	observations    map[string]Observation
	mediaAssets     map[string]MediaAsset
	documents       map[string]Document
	classifications map[string]ObservationClassification
	nextSeq         int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		observations:    map[string]Observation{},
		mediaAssets:     map[string]MediaAsset{},
		documents:       map[string]Document{},
		classifications: map[string]ObservationClassification{},
	}
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) CreateObservation(ctx context.Context, o Observation) (Observation, error) {
	o.ID = f.nextID("obs")
	count := 0
	for _, existing := range f.observations {
		if existing.ProjectID == o.ProjectID {
			count++
		}
	}
	o.SequenceNumber = count + 1
	f.observations[o.ID] = o
	return o, nil
}

func (f *fakeRepository) FindObservationByID(ctx context.Context, observationID string) (Observation, error) {
	o, ok := f.observations[observationID]
	if !ok {
		return Observation{}, ErrObservationNotFound
	}
	return o, nil
}

func (f *fakeRepository) ListObservationsByProject(ctx context.Context, projectID string) ([]Observation, error) {
	var out []Observation
	for _, o := range f.observations {
		if o.ProjectID == projectID {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeRepository) UpdateObservation(ctx context.Context, observationID string, o Observation) (Observation, error) {
	if _, ok := f.observations[observationID]; !ok {
		return Observation{}, ErrObservationNotFound
	}
	o.ID = observationID
	f.observations[observationID] = o
	return o, nil
}

func (f *fakeRepository) HideObservation(ctx context.Context, observationID string) error {
	o, ok := f.observations[observationID]
	if !ok {
		return ErrObservationNotFound
	}
	o.IsHidden = true
	f.observations[observationID] = o
	return nil
}

func (f *fakeRepository) CreateMediaAsset(ctx context.Context, m MediaAsset) (MediaAsset, error) {
	m.ID = f.nextID("media")
	f.mediaAssets[m.ID] = m
	return m, nil
}

func (f *fakeRepository) FindMediaAssetByID(ctx context.Context, mediaAssetID string) (MediaAsset, error) {
	m, ok := f.mediaAssets[mediaAssetID]
	if !ok {
		return MediaAsset{}, ErrMediaAssetNotFound
	}
	return m, nil
}

func (f *fakeRepository) ListMediaAssetsByOwner(ctx context.Context, ownerType, ownerID string) ([]MediaAsset, error) {
	var out []MediaAsset
	for _, m := range f.mediaAssets {
		if m.OwnerType == ownerType && m.OwnerID == ownerID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeRepository) MarkMediaAssetAvailable(ctx context.Context, mediaAssetID string) error {
	m, ok := f.mediaAssets[mediaAssetID]
	if !ok {
		return ErrMediaAssetNotFound
	}
	m.Status = MediaStatusAvailable
	f.mediaAssets[mediaAssetID] = m
	return nil
}

func (f *fakeRepository) CreateDocumentWithMedia(ctx context.Context, d Document, m MediaAsset) (Document, error) {
	m.ID = f.nextID("media")
	f.mediaAssets[m.ID] = m
	d.MediaAssetID = m.ID
	f.documents[d.ID] = d
	return d, nil
}

func (f *fakeRepository) FindDocumentByID(ctx context.Context, documentID string) (Document, error) {
	d, ok := f.documents[documentID]
	if !ok {
		return Document{}, ErrDocumentNotFound
	}
	return d, nil
}

func (f *fakeRepository) ListDocumentsByProject(ctx context.Context, projectID string) ([]Document, error) {
	var out []Document
	for _, d := range f.documents {
		if d.ProjectID == projectID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeRepository) CreateClassification(ctx context.Context, c ObservationClassification) (ObservationClassification, error) {
	c.ID = f.nextID("class")
	f.classifications[c.ID] = c
	return c, nil
}

func (f *fakeRepository) FindClassificationByID(ctx context.Context, classificationID string) (ObservationClassification, error) {
	c, ok := f.classifications[classificationID]
	if !ok {
		return ObservationClassification{}, ErrClassificationNotFound
	}
	return c, nil
}

func (f *fakeRepository) ListClassificationsByOrg(ctx context.Context, organizationID string) ([]ObservationClassification, error) {
	var out []ObservationClassification
	for _, c := range f.classifications {
		if c.OrganizationID != nil && *c.OrganizationID == organizationID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeRepository) ListPlatformClassifications(ctx context.Context) ([]ObservationClassification, error) {
	var out []ObservationClassification
	for _, c := range f.classifications {
		if c.OrganizationID == nil {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeRepository) DeleteClassification(ctx context.Context, classificationID string) error {
	if _, ok := f.classifications[classificationID]; !ok {
		return ErrClassificationNotFound
	}
	for _, o := range f.observations {
		if o.ClassificationID != nil && *o.ClassificationID == classificationID {
			return ErrClassificationInUse
		}
	}
	delete(f.classifications, classificationID)
	return nil
}

// fakeMembers and fakePerms let tests grant/deny membership and specific
// permissions per (userID, projectID[, permissionKey]).
type fakeMembers struct {
	members map[string]bool // "userID|projectID"
}

func (f fakeMembers) IsProjectMember(ctx context.Context, userID, projectID string) (bool, error) {
	return f.members[userID+"|"+projectID], nil
}

type fakePerms struct {
	granted map[string]bool // "userID|projectID|permissionKey"
}

func (f fakePerms) CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+projectID+"|"+permissionKey], nil
}

type fakeStorage struct{}

func (fakeStorage) PresignUpload(ctx context.Context, key, contentType string) (string, error) {
	return "https://spaces.example/" + key + "?upload", nil
}

func (fakeStorage) PresignDownload(ctx context.Context, key string) (string, error) {
	return "https://spaces.example/" + key + "?download", nil
}

// fakeOrgMembers, fakeOrgPerms, fakePlatformAdmin, and fakePlanFeatures
// let tests grant/deny the organization-scoped checks that gate
// observation classification management.
type fakeOrgMembers struct {
	members map[string]bool // "userID|organizationID"
}

func (f fakeOrgMembers) IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error) {
	return f.members[userID+"|"+organizationID], nil
}

type fakeOrgPerms struct {
	granted map[string]bool // "userID|organizationID|permissionKey"
}

func (f fakeOrgPerms) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+organizationID+"|"+permissionKey], nil
}

type fakePlatformAdmin struct {
	admins map[string]bool // userID
}

func (f fakePlatformAdmin) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	return f.admins[userID], nil
}

type fakePlanFeatures struct {
	enabled map[string]bool // "organizationID|featureKey"
}

func (f fakePlanFeatures) HasFeature(ctx context.Context, organizationID, featureKey string) (json.RawMessage, bool, error) {
	if !f.enabled[organizationID+"|"+featureKey] {
		return nil, false, nil
	}
	return json.RawMessage("true"), true, nil
}

// fakeProjectLookup resolves a project to a fixed organization for tests
// that need ConfirmObservationMediaUpload's usage tracking to find one —
// unset entries resolve to "", which trackUsage's caller treats as "skip
// tracking" (see Service.ConfirmObservationMediaUpload).
type fakeProjectLookup struct {
	orgByProject map[string]string
}

func (f fakeProjectLookup) FindProjectOrganizationID(ctx context.Context, projectID string) (string, error) {
	return f.orgByProject[projectID], nil
}

// fakeUsageTracker is an in-memory UsageTracker — most tests only need
// Service's calls to it not to fail, not to assert on billing semantics
// (that's billing/postgres's own IncrementUsage tests); the one that does
// (TestService_ConfirmObservationMediaUpload_TracksUsage) uses its deltas.
type fakeUsageTracker struct {
	deltas map[string]int // "organizationID|assetType" -> running total
}

func (f *fakeUsageTracker) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	if f.deltas == nil {
		f.deltas = map[string]int{}
	}
	f.deltas[organizationID+"|"+assetType] += delta
	return nil
}

func newTestService(repo Repository, members map[string]bool, granted map[string]bool) *Service {
	return NewService(repo, fakeMembers{members: members}, fakePerms{granted: granted}, fakeStorage{},
		fakeOrgMembers{}, fakeOrgPerms{}, fakePlatformAdmin{}, fakePlanFeatures{},
		fakeProjectLookup{orgByProject: map[string]string{"project-1": "org-1"}}, &fakeUsageTracker{})
}

func TestService_CreateObservation_RequiresPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil)

	_, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindPhotoReport, "leak", nil, nil, nil, "")
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
}

func TestService_CreateObservation_AssignsSequenceNumbers(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|observation.create": true}
	svc := newTestService(repo, nil, granted)

	first, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindFieldNote, "first", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}
	second, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindFieldNote, "second", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}
	if first.SequenceNumber != 1 || second.SequenceNumber != 2 {
		t.Errorf("expected sequence numbers 1, 2; got %d, %d", first.SequenceNumber, second.SequenceNumber)
	}
}

func TestService_HideObservation_RequiresDeletePermission(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|observation.create": true}
	svc := newTestService(repo, nil, granted)

	o, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindPhotoReport, "crack", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}

	if err := svc.HideObservation(context.Background(), "user-1", o.ID); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied without observation.delete, got %v", err)
	}

	granted["user-1|project-1|observation.delete"] = true
	if err := svc.HideObservation(context.Background(), "user-1", o.ID); err != nil {
		t.Fatalf("HideObservation: %v", err)
	}
	hidden, _ := repo.FindObservationByID(context.Background(), o.ID)
	if !hidden.IsHidden {
		t.Error("expected observation to be hidden")
	}
}

func TestService_GetObservation_RequiresMembership(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|observation.create": true}
	svc := newTestService(repo, map[string]bool{"user-1|project-1": true}, granted)

	o, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindPhotoReport, "crack", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}

	if _, err := svc.GetObservation(context.Background(), "stranger", o.ID); !errors.Is(err, ErrNotAMember) {
		t.Fatalf("expected ErrNotAMember, got %v", err)
	}
	if _, err := svc.GetObservation(context.Background(), "user-1", o.ID); err != nil {
		t.Fatalf("GetObservation: %v", err)
	}
}

func TestService_RequestAndConfirmObservationMediaUpload(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|observation.create": true}
	svc := newTestService(repo, nil, granted)

	o, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindPhotoReport, "crack", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}

	asset, uploadURL, err := svc.RequestObservationMediaUpload(context.Background(), "user-1", o.ID, "image/jpeg", 2048, "mobile", "closeup", nil, nil)
	if err != nil {
		t.Fatalf("RequestObservationMediaUpload: %v", err)
	}
	if asset.Status != MediaStatusPending {
		t.Errorf("expected pending status, got %q", asset.Status)
	}
	if uploadURL == "" {
		t.Error("expected a non-empty upload URL")
	}

	confirmed, err := svc.ConfirmObservationMediaUpload(context.Background(), "user-1", asset.ID)
	if err != nil {
		t.Fatalf("ConfirmObservationMediaUpload: %v", err)
	}
	if confirmed.Status != MediaStatusAvailable {
		t.Errorf("expected available status after confirm, got %q", confirmed.Status)
	}

	if _, err := svc.ConfirmObservationMediaUpload(context.Background(), "user-1", asset.ID); !errors.Is(err, ErrMediaNotPending) {
		t.Fatalf("expected ErrMediaNotPending on double confirm, got %v", err)
	}
}

func TestService_ConfirmObservationMediaUpload_TracksUsage(t *testing.T) {
	repo := newFakeRepository()
	usage := &fakeUsageTracker{}
	svc := NewService(repo, fakeMembers{}, fakePerms{granted: map[string]bool{"user-1|project-1|observation.create": true}}, fakeStorage{},
		fakeOrgMembers{}, fakeOrgPerms{}, fakePlatformAdmin{}, fakePlanFeatures{},
		fakeProjectLookup{orgByProject: map[string]string{"project-1": "org-1"}}, usage)

	o, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindPhotoReport, "crack", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}
	asset, _, err := svc.RequestObservationMediaUpload(context.Background(), "user-1", o.ID, "image/jpeg", 4*1024*1024, "mobile", "closeup", nil, nil)
	if err != nil {
		t.Fatalf("RequestObservationMediaUpload: %v", err)
	}
	if _, err := svc.ConfirmObservationMediaUpload(context.Background(), "user-1", asset.ID); err != nil {
		t.Fatalf("ConfirmObservationMediaUpload: %v", err)
	}

	if got := usage.deltas["org-1|photo_report"]; got != 1 {
		t.Errorf("usage delta for org-1|photo_report = %d, want 1", got)
	}
	const photoSizeBytes = 4 * 1024 * 1024
	if got := usage.deltas["org-1|storage_gb"]; got != photoSizeBytes {
		t.Errorf("usage delta for org-1|storage_gb = %d, want %d (raw bytes, not whole GB)", got, photoSizeBytes)
	}
}

func TestService_CreateDocument_RequiresUploadPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil)

	_, _, err := svc.CreateDocument(context.Background(), "user-1", "project-1", "Permit", CategoryLegal, "application/pdf", 4096)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
}

func TestService_CreateAndConfirmDocument(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|document.upload": true}
	svc := newTestService(repo, nil, granted)

	doc, uploadURL, err := svc.CreateDocument(context.Background(), "user-1", "project-1", "Permit", CategoryLegal, "application/pdf", 4096)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if uploadURL == "" {
		t.Error("expected a non-empty upload URL")
	}

	pendingMedia, err := repo.FindMediaAssetByID(context.Background(), doc.MediaAssetID)
	if err != nil {
		t.Fatalf("FindMediaAssetByID: %v", err)
	}
	if pendingMedia.Status != MediaStatusPending {
		t.Errorf("expected the document's media asset to start pending, got %q", pendingMedia.Status)
	}
	if pendingMedia.OwnerType != OwnerTypeDocument || pendingMedia.OwnerID != doc.ID {
		t.Errorf("expected media asset owned by the document itself, got owner_type=%q owner_id=%q", pendingMedia.OwnerType, pendingMedia.OwnerID)
	}

	confirmed, err := svc.ConfirmDocumentUpload(context.Background(), "user-1", doc.ID)
	if err != nil {
		t.Fatalf("ConfirmDocumentUpload: %v", err)
	}
	_ = confirmed
	availableMedia, _ := repo.FindMediaAssetByID(context.Background(), doc.MediaAssetID)
	if availableMedia.Status != MediaStatusAvailable {
		t.Errorf("expected media asset available after confirm, got %q", availableMedia.Status)
	}
}

func TestService_ConfirmDocumentUpload_TracksStorageUsage(t *testing.T) {
	repo := newFakeRepository()
	usage := &fakeUsageTracker{}
	svc := NewService(repo, fakeMembers{}, fakePerms{granted: map[string]bool{"user-1|project-1|document.upload": true}}, fakeStorage{},
		fakeOrgMembers{}, fakeOrgPerms{}, fakePlatformAdmin{}, fakePlanFeatures{},
		fakeProjectLookup{orgByProject: map[string]string{"project-1": "org-1"}}, usage)

	doc, _, err := svc.CreateDocument(context.Background(), "user-1", "project-1", "Permit", CategoryLegal, "application/pdf", 4096)
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	if _, err := svc.ConfirmDocumentUpload(context.Background(), "user-1", doc.ID); err != nil {
		t.Fatalf("ConfirmDocumentUpload: %v", err)
	}

	if got := usage.deltas["org-1|storage_gb"]; got != 4096 {
		t.Errorf("usage delta for org-1|storage_gb = %d, want 4096 (the document's raw byte size)", got)
	}
}

func TestService_ListDocuments_RequiresMembership(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|document.upload": true}
	svc := newTestService(repo, map[string]bool{"user-1|project-1": true}, granted)

	if _, _, err := svc.CreateDocument(context.Background(), "user-1", "project-1", "Permit", CategoryLegal, "application/pdf", 4096); err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	if _, err := svc.ListDocuments(context.Background(), "stranger", "project-1"); !errors.Is(err, ErrNotAMember) {
		t.Fatalf("expected ErrNotAMember, got %v", err)
	}
	list, err := svc.ListDocuments(context.Background(), "user-1", "project-1")
	if err != nil {
		t.Fatalf("ListDocuments: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("expected 1 document, got %d", len(list))
	}
}

func TestService_ListClassifications_FallsBackToPlatformDefault(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeMembers{}, fakePerms{}, fakeStorage{},
		fakeOrgMembers{members: map[string]bool{"user-1|org-1": true}},
		fakeOrgPerms{}, fakePlatformAdmin{}, fakePlanFeatures{}, fakeProjectLookup{}, &fakeUsageTracker{})

	platform, _ := repo.CreateClassification(context.Background(), ObservationClassification{Label: "Minor", SortOrder: 1})

	list, err := svc.ListClassifications(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("ListClassifications: %v", err)
	}
	if len(list) != 1 || list[0].ID != platform.ID {
		t.Fatalf("expected the platform default list, got %+v", list)
	}

	orgID := "org-1"
	ownLevel, _ := repo.CreateClassification(context.Background(), ObservationClassification{OrganizationID: &orgID, Label: "Custom", SortOrder: 1})

	list, err = svc.ListClassifications(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("ListClassifications: %v", err)
	}
	if len(list) != 1 || list[0].ID != ownLevel.ID {
		t.Fatalf("expected the organization's own list once it has one, got %+v", list)
	}
}

func TestService_ListClassifications_RequiresOrgMembership(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeMembers{}, fakePerms{}, fakeStorage{}, fakeOrgMembers{}, fakeOrgPerms{}, fakePlatformAdmin{}, fakePlanFeatures{}, fakeProjectLookup{}, &fakeUsageTracker{})

	if _, err := svc.ListClassifications(context.Background(), "stranger", "org-1"); !errors.Is(err, ErrNotAnOrgMember) {
		t.Fatalf("expected ErrNotAnOrgMember, got %v", err)
	}
}

func TestService_CreateClassification_PlatformRequiresPlatformAdmin(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeMembers{}, fakePerms{}, fakeStorage{}, fakeOrgMembers{}, fakeOrgPerms{},
		fakePlatformAdmin{admins: map[string]bool{"admin-1": true}}, fakePlanFeatures{}, fakeProjectLookup{}, &fakeUsageTracker{})

	if _, err := svc.CreateClassification(context.Background(), "user-1", nil, "Severe", 6); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied for a non-platform-admin, got %v", err)
	}
	if _, err := svc.CreateClassification(context.Background(), "admin-1", nil, "Severe", 6); err != nil {
		t.Fatalf("CreateClassification: %v", err)
	}
}

func TestService_CreateClassification_OrgDoesNotRequirePlanFeatureYet(t *testing.T) {
	// Custom classifications are free for every organization for now
	// (product decision: hold off on billing gates until the feature has
	// shipped and been seen working) — an org with the manage permission
	// can create its own list regardless of the custom_observation_classifications
	// plan feature.
	repo := newFakeRepository()
	freeOrgID := "org-2"
	freeGranted := map[string]bool{"user-1|org-2|observation_classification.manage": true}
	svc := NewService(repo, fakeMembers{}, fakePerms{}, fakeStorage{}, fakeOrgMembers{},
		fakeOrgPerms{granted: freeGranted}, fakePlatformAdmin{}, fakePlanFeatures{}, fakeProjectLookup{}, &fakeUsageTracker{})
	if _, err := svc.CreateClassification(context.Background(), "user-1", &freeOrgID, "Custom", 1); err != nil {
		t.Fatalf("expected an org without the plan feature to still create its own classification, got %v", err)
	}
}

func TestService_DeleteClassification_RefusesWhileInUse(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeMembers{members: map[string]bool{"user-1|project-1": true}},
		fakePerms{granted: map[string]bool{"user-1|project-1|observation.create": true}}, fakeStorage{},
		fakeOrgMembers{}, fakeOrgPerms{}, fakePlatformAdmin{admins: map[string]bool{"admin-1": true}}, fakePlanFeatures{},
		fakeProjectLookup{}, &fakeUsageTracker{})

	level, err := svc.CreateClassification(context.Background(), "admin-1", nil, "Minor", 1)
	if err != nil {
		t.Fatalf("CreateClassification: %v", err)
	}
	if _, err := svc.CreateObservation(context.Background(), "user-1", "project-1", KindFieldNote, "crack", &level.ID, nil, nil, ""); err != nil {
		t.Fatalf("CreateObservation: %v", err)
	}

	if err := svc.DeleteClassification(context.Background(), "admin-1", level.ID); !errors.Is(err, ErrClassificationInUse) {
		t.Fatalf("expected ErrClassificationInUse, got %v", err)
	}
}
