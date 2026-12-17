package sync

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// --- fakes ---

type fakeRepository struct {
	mutations     map[string]string // "userID|idempotencyKey" -> serverID
	sessions      map[string]map[string]any
	nextSessionID int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{mutations: map[string]string{}, sessions: map[string]map[string]any{}}
}

func (f *fakeRepository) FindMutation(ctx context.Context, userID, idempotencyKey string) (string, bool, error) {
	id, ok := f.mutations[userID+"|"+idempotencyKey]
	return id, ok, nil
}

func (f *fakeRepository) RecordMutation(ctx context.Context, userID, idempotencyKey, entityType, serverID string) error {
	f.mutations[userID+"|"+idempotencyKey] = serverID
	return nil
}

func (f *fakeRepository) CreateSyncSession(ctx context.Context, userID string, manifest []byte) (string, error) {
	f.nextSessionID++
	id := "session-" + string(rune('0'+f.nextSessionID))
	f.sessions[id] = map[string]any{"status": "processing"}
	return id, nil
}

func (f *fakeRepository) CompleteSyncSession(ctx context.Context, sessionID, status string, processedUUIDs, failedUUIDs []string) error {
	f.sessions[sessionID] = map[string]any{"status": status, "processed": processedUUIDs, "failed": failedUUIDs}
	return nil
}

func (f *fakeRepository) Pull(ctx context.Context, projectIDs []string, cursor int64, limit int) (PullPage, error) {
	return PullPage{NextCursor: cursor}, nil
}

type fakeProjectScope struct {
	projectIDs []string
}

func (f fakeProjectScope) ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error) {
	return f.projectIDs, nil
}

type fakeProjects struct {
	nextID         int
	nextSnapshotID int
	err            error
	created        []string
}

func (f *fakeProjects) CreateProject(ctx context.Context, userID, organizationID, name string, address []byte, latitude, longitude, investmentAmount, surfaceArea *float64) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.nextID++
	id := "project-" + string(rune('0'+f.nextID))
	f.created = append(f.created, id)
	return id, nil
}

func (f *fakeProjects) ConfirmProjectLocation(ctx context.Context, userID, projectID string, latitude, longitude float64) error {
	return f.err
}

func (f *fakeProjects) LogProjectProgress(ctx context.Context, userID, projectID, recordedOn string, percent int) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.nextSnapshotID++
	id := "snapshot-" + string(rune('0'+f.nextSnapshotID))
	f.created = append(f.created, id)
	return id, nil
}

type fakeObservations struct {
	created []struct{ projectID, kind string }
	err     error
}

func (f *fakeObservations) CreateObservation(ctx context.Context, userID, projectID, kind, comment string, classificationID *string, latitude, longitude *float64, createdFrom string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.created = append(f.created, struct{ projectID, kind string }{projectID, kind})
	return "observation-1", nil
}

type fakeDocuments struct {
	lastProjectID string
}

func (f *fakeDocuments) CreateDocument(ctx context.Context, userID, projectID, title, category, mimeType string, sizeBytes int64) (string, string, error) {
	f.lastProjectID = projectID
	return "document-1", "https://upload.example/presigned", nil
}

type fakeChecklists struct {
	lastProjectID string
	filled        bool
	finished      bool
	items         []ChecklistItemResult
}

func (f *fakeChecklists) CreateChecklist(ctx context.Context, userID, projectID, templateID, location string) (string, []ChecklistItemResult, error) {
	f.lastProjectID = projectID
	items := f.items
	if items == nil {
		items = []ChecklistItemResult{{ID: "item-1", ChecklistTemplateItemID: "tmpl-item-1", Concept: "Fire extinguisher present"}}
	}
	return "checklist-1", items, nil
}

func (f *fakeChecklists) FillChecklistItem(ctx context.Context, userID, checklistID, itemID string, passes *bool, comment string) error {
	f.filled = true
	return nil
}

func (f *fakeChecklists) FinishChecklist(ctx context.Context, userID, checklistID string) error {
	f.finished = true
	return nil
}

type fakeMinutes struct {
	lastProjectID string
	lastPoints    []PointInput
}

func (f *fakeMinutes) CreateMinute(ctx context.Context, userID, projectID, topic string, points []PointInput, participants []ParticipantInput) (string, error) {
	f.lastProjectID = projectID
	f.lastPoints = points
	return "minute-1", nil
}

func newTestService(repo Repository, projects ProjectCreator, observations ObservationCreator, documents DocumentCreator, checklists ChecklistCreator, minutes MinuteCreator) *Service {
	return NewService(repo, fakeProjectScope{}, projects, observations, documents, checklists, minutes)
}

// --- tests ---

func TestService_Push_CreatesProjectThenChildEntityResolvingTempID(t *testing.T) {
	repo := newFakeRepository()
	fakeProj := &fakeProjects{}
	fakeObs := &fakeObservations{}
	svc := newTestService(repo, fakeProj, fakeObs, &fakeDocuments{}, &fakeChecklists{}, &fakeMinutes{})

	mutations := []Mutation{
		{ClientUUID: "temp-project-1", EntityType: EntityTypeProject, IdempotencyKey: "key-1",
			Payload: json.RawMessage(`{"organization_id":"org-1","name":"Site A"}`)},
		{ClientUUID: "temp-obs-1", EntityType: EntityTypeObservation, IdempotencyKey: "key-2",
			Payload: json.RawMessage(`{"project_id":"temp-project-1","kind":"photo_report","comment":"crack"}`)},
	}

	result, err := svc.Push(context.Background(), "user-1", mutations)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if result.Status != SessionStatusCompleted {
		t.Fatalf("expected completed status, got %s", result.Status)
	}
	if len(fakeObs.created) != 1 || fakeObs.created[0].projectID != "project-1" {
		t.Fatalf("expected observation created against resolved project id, got %+v", fakeObs.created)
	}
	if result.Results[1].ServerID != "observation-1" {
		t.Fatalf("unexpected result: %+v", result.Results[1])
	}
}

func TestService_Push_IdempotentRetryDoesNotReapply(t *testing.T) {
	repo := newFakeRepository()
	fakeProj := &fakeProjects{}
	svc := newTestService(repo, fakeProj, &fakeObservations{}, &fakeDocuments{}, &fakeChecklists{}, &fakeMinutes{})

	mutation := Mutation{ClientUUID: "temp-1", EntityType: EntityTypeProject, IdempotencyKey: "key-1",
		Payload: json.RawMessage(`{"organization_id":"org-1","name":"Site A"}`)}

	if _, err := svc.Push(context.Background(), "user-1", []Mutation{mutation}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if len(fakeProj.created) != 1 {
		t.Fatalf("expected exactly one project created, got %d", len(fakeProj.created))
	}

	// A retried push of the exact same mutation (e.g. after a dropped
	// response) must not create a second project.
	if _, err := svc.Push(context.Background(), "user-1", []Mutation{mutation}); err != nil {
		t.Fatalf("Push (retry): %v", err)
	}
	if len(fakeProj.created) != 1 {
		t.Fatalf("expected the retried mutation to be deduped, got %d projects created", len(fakeProj.created))
	}
}

func TestService_Push_OneFailureDoesNotAbortTheBatch(t *testing.T) {
	repo := newFakeRepository()
	fakeObs := &fakeObservations{err: errors.New("permission denied")}
	fakeChk := &fakeChecklists{}
	svc := newTestService(repo, &fakeProjects{}, fakeObs, &fakeDocuments{}, fakeChk, &fakeMinutes{})

	mutations := []Mutation{
		{ClientUUID: "temp-obs-1", EntityType: EntityTypeObservation, IdempotencyKey: "key-1",
			Payload: json.RawMessage(`{"project_id":"project-1","kind":"photo_report"}`)},
		{ClientUUID: "temp-checklist-1", EntityType: EntityTypeChecklist, IdempotencyKey: "key-2",
			Payload: json.RawMessage(`{"project_id":"project-1","checklist_template_id":"tmpl-1","location":"Floor 1"}`)},
	}

	result, err := svc.Push(context.Background(), "user-1", mutations)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if result.Status != SessionStatusPartial {
		t.Fatalf("expected partial status, got %s", result.Status)
	}
	if result.Results[0].Status != MutationStatusFailed {
		t.Fatalf("expected the observation mutation to be reported failed, got %+v", result.Results[0])
	}
	if result.Results[1].Status != MutationStatusProcessed || fakeChk.lastProjectID != "project-1" {
		t.Fatalf("expected the checklist mutation to still succeed, got %+v", result.Results[1])
	}
	// The seeded items must round-trip to the client — without this, a
	// checklist created fully offline has no way to learn its items' ids,
	// since FillChecklistItem's item id is never resolved through
	// ClientUUID mapping like every other entity reference is.
	if len(result.Results[1].Items) != 1 || result.Results[1].Items[0].ID != "item-1" {
		t.Fatalf("expected the checklist's seeded items to be returned, got %+v", result.Results[1].Items)
	}
}

func TestService_Push_UnknownEntityTypeFails(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, &fakeProjects{}, &fakeObservations{}, &fakeDocuments{}, &fakeChecklists{}, &fakeMinutes{})

	result, err := svc.Push(context.Background(), "user-1", []Mutation{
		{ClientUUID: "temp-1", EntityType: "not_a_real_type", Payload: json.RawMessage(`{}`)},
	})
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if result.Status != SessionStatusFailed || result.Results[0].Error != ErrUnknownEntityType.Error() {
		t.Fatalf("expected ErrUnknownEntityType, got %+v", result.Results[0])
	}
}

func TestService_Push_ChecklistFillAndFinishResolveTempID(t *testing.T) {
	repo := newFakeRepository()
	fakeChk := &fakeChecklists{}
	svc := newTestService(repo, &fakeProjects{}, &fakeObservations{}, &fakeDocuments{}, fakeChk, &fakeMinutes{})

	mutations := []Mutation{
		{ClientUUID: "temp-checklist-1", EntityType: EntityTypeChecklist, IdempotencyKey: "key-1",
			Payload: json.RawMessage(`{"project_id":"project-1","checklist_template_id":"tmpl-1","location":"Floor 1"}`)},
		{ClientUUID: "temp-fill-1", EntityType: EntityTypeChecklistItemFill, IdempotencyKey: "key-2",
			Payload: json.RawMessage(`{"checklist_id":"temp-checklist-1","item_id":"item-1","passes":true}`)},
		{ClientUUID: "temp-finish-1", EntityType: EntityTypeChecklistFinish, IdempotencyKey: "key-3",
			Payload: json.RawMessage(`{"checklist_id":"temp-checklist-1"}`)},
	}

	result, err := svc.Push(context.Background(), "user-1", mutations)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if result.Status != SessionStatusCompleted {
		t.Fatalf("expected completed status, got %s: %+v", result.Status, result.Results)
	}
	if !fakeChk.filled || !fakeChk.finished {
		t.Fatalf("expected fill and finish to be applied, got %+v", fakeChk)
	}
	if result.Results[1].ServerID != "checklist-1" || result.Results[2].ServerID != "checklist-1" {
		t.Fatalf("expected fill/finish results to report the resolved checklist id, got %+v", result.Results)
	}
}

func TestService_Push_ProjectLocationConfirmAndProgressSnapshotResolveTempID(t *testing.T) {
	repo := newFakeRepository()
	fakeProj := &fakeProjects{}
	svc := newTestService(repo, fakeProj, &fakeObservations{}, &fakeDocuments{}, &fakeChecklists{}, &fakeMinutes{})

	mutations := []Mutation{
		{ClientUUID: "temp-project-1", EntityType: EntityTypeProject, IdempotencyKey: "key-1",
			Payload: json.RawMessage(`{"organization_id":"org-1","name":"Site A"}`)},
		{ClientUUID: "temp-location-1", EntityType: EntityTypeProjectLocationConfirm, IdempotencyKey: "key-2",
			Payload: json.RawMessage(`{"project_id":"temp-project-1","latitude":1.5,"longitude":2.5}`)},
		{ClientUUID: "temp-snapshot-1", EntityType: EntityTypeProjectProgressSnapshot, IdempotencyKey: "key-3",
			Payload: json.RawMessage(`{"project_id":"temp-project-1","recorded_on":"2026-01-01","percent":50}`)},
	}

	result, err := svc.Push(context.Background(), "user-1", mutations)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if result.Status != SessionStatusCompleted {
		t.Fatalf("expected completed status, got %s: %+v", result.Status, result.Results)
	}
	// Location confirm isn't a "creating" mutation — it reports the
	// project's own (already-resolved) id, same as checklist_item_fill
	// reports its checklist's id.
	if result.Results[1].ServerID != "project-1" {
		t.Fatalf("expected location-confirm result to report the resolved project id, got %+v", result.Results[1])
	}
	// Progress snapshot *is* a creating mutation — it gets its own new id.
	if result.Results[2].ServerID != "snapshot-1" {
		t.Fatalf("expected progress-snapshot result to report a new snapshot id, got %+v", result.Results[2])
	}
}

func TestService_Pull_EmptyScopeReturnsCursorUnchanged(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo, fakeProjectScope{projectIDs: nil}, &fakeProjects{}, &fakeObservations{}, &fakeDocuments{}, &fakeChecklists{}, &fakeMinutes{})

	page, err := svc.Pull(context.Background(), "user-1", 42, 100)
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if page.NextCursor != 42 || len(page.Entities) != 0 {
		t.Fatalf("expected an empty page with cursor unchanged, got %+v", page)
	}
}

// Entity and PullPage used to have no json tags at all, so GET
// /sync/pull actually serialized as {"Entities":[{"EntityType":...}]}
// — PascalCase, inconsistent with every other response in this API
// (and silently unparseable by a client expecting snake_case). A plain
// round trip through sync.Entity/PullPage wouldn't have caught this,
// since unmarshaling back into the same untagged struct works
// regardless of tags; this asserts the raw wire bytes directly.
func TestPullPage_MarshalsWithSnakeCaseFields(t *testing.T) {
	page := PullPage{
		Entities: []Entity{
			{EntityType: EntityTypeProject, ID: "project-1", SyncSeq: 7, Payload: json.RawMessage(`{"name":"Site A"}`)},
		},
		NextCursor: 7,
	}

	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if _, ok := decoded["next_cursor"]; !ok {
		t.Fatalf("expected a next_cursor field, got %s", raw)
	}
	entities, ok := decoded["entities"].([]any)
	if !ok || len(entities) != 1 {
		t.Fatalf("expected an entities field with one entry, got %s", raw)
	}
	entity := entities[0].(map[string]any)
	for _, field := range []string{"entity_type", "id", "sync_seq", "payload"} {
		if _, ok := entity[field]; !ok {
			t.Fatalf("expected entity field %q, got %s", field, raw)
		}
	}
}
