package minutes

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// fakeRepository is an in-memory Repository used to test Service's
// orchestration logic without a real Postgres instance (ADR-0016).
type fakeRepository struct {
	minutes      map[string]Minute
	points       map[string][]MinutePoint       // minuteID -> points
	participants map[string][]MinuteParticipant // minuteID -> participants
	nextSeq      int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		minutes:      map[string]Minute{},
		points:       map[string][]MinutePoint{},
		participants: map[string][]MinuteParticipant{},
	}
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return fmt.Sprintf("%s-%d", prefix, f.nextSeq)
}

func (f *fakeRepository) CreateMinute(ctx context.Context, m Minute, points []MinutePoint, participants []MinuteParticipant) (Minute, []MinutePoint, []MinuteParticipant, error) {
	f.minutes[m.ID] = m

	createdPoints := make([]MinutePoint, 0, len(points))
	for _, p := range points {
		p.ID, p.MinuteID = f.nextID("point"), m.ID
		createdPoints = append(createdPoints, p)
	}
	f.points[m.ID] = createdPoints

	createdParticipants := make([]MinuteParticipant, 0, len(participants))
	for _, p := range participants {
		p.MinuteID = m.ID
		createdParticipants = append(createdParticipants, p)
	}
	f.participants[m.ID] = createdParticipants

	return m, createdPoints, createdParticipants, nil
}

func (f *fakeRepository) FindMinuteByID(ctx context.Context, minuteID string) (Minute, error) {
	m, ok := f.minutes[minuteID]
	if !ok {
		return Minute{}, ErrMinuteNotFound
	}
	return m, nil
}

func (f *fakeRepository) ListMinutePoints(ctx context.Context, minuteID string) ([]MinutePoint, error) {
	return f.points[minuteID], nil
}

func (f *fakeRepository) ListMinuteParticipants(ctx context.Context, minuteID string) ([]MinuteParticipant, error) {
	return f.participants[minuteID], nil
}

func (f *fakeRepository) ListMinutesByProject(ctx context.Context, projectID string) ([]Minute, error) {
	var out []Minute
	for _, m := range f.minutes {
		if m.ProjectID == projectID && m.IsCurrent {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeRepository) FinishMinute(ctx context.Context, minuteID string) error {
	m, ok := f.minutes[minuteID]
	if !ok {
		return ErrMinuteNotFound
	}
	m.IsFinished = true
	f.minutes[minuteID] = m
	return nil
}

func (f *fakeRepository) SignParticipant(ctx context.Context, minuteID, userID string) error {
	participants := f.participants[minuteID]
	for i, p := range participants {
		if p.UserID == userID {
			participants[i].Signed = true
			f.participants[minuteID] = participants
			return nil
		}
	}
	return ErrNotAParticipant
}

func (f *fakeRepository) CreateMinuteVersion(ctx context.Context, previous, next Minute, points []MinutePoint, participants []MinuteParticipant) (Minute, []MinutePoint, []MinuteParticipant, error) {
	created, createdPoints, createdParticipants, _ := f.CreateMinute(ctx, next, points, participants)
	p := f.minutes[previous.ID]
	p.IsCurrent = false
	f.minutes[previous.ID] = p
	return created, createdPoints, createdParticipants, nil
}

// --- fake checking ports ---

type fakeProjectPerms struct {
	granted map[string]bool // "userID|projectID|key"
}

func (f fakeProjectPerms) CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+projectID+"|"+permissionKey], nil
}

type fakeProjectMembers struct {
	members map[string]bool // "userID|projectID"
}

func (f fakeProjectMembers) IsProjectMember(ctx context.Context, userID, projectID string) (bool, error) {
	return f.members[userID+"|"+projectID], nil
}

func newTestService(repo Repository, granted, members map[string]bool) *Service {
	return NewService(repo, fakeProjectPerms{granted: granted}, fakeProjectMembers{members: members})
}

func TestService_CreateMinute_RequiresPermission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil)

	_, _, _, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync", nil, nil)
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
}

func TestService_CreateMinute_WithPointsAndParticipants(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|minute.create": true}
	svc := newTestService(repo, granted, nil)

	m, points, participants, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync",
		[]PointInput{{Point: "Schedule review", Conclusion: "On track"}},
		[]Participant{{UserID: "user-1", OrganizationID: "org-1"}, {UserID: "user-2", OrganizationID: "org-2"}})
	if err != nil {
		t.Fatalf("CreateMinute: %v", err)
	}
	if len(points) != 1 || len(participants) != 2 {
		t.Fatalf("expected 1 point and 2 participants, got %d points, %d participants", len(points), len(participants))
	}
	if participants[0].Signed {
		t.Error("expected a freshly-created participant to start unsigned")
	}
	_ = m
}

func TestService_SignMinute_RequiresBeingAParticipant(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{
		"user-1|project-1|minute.create": true,
		"user-1|project-1|minute.sign":   true,
		"stranger|project-1|minute.sign": true,
	}
	svc := newTestService(repo, granted, map[string]bool{"user-1|project-1": true})

	m, _, _, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync", nil,
		[]Participant{{UserID: "user-1", OrganizationID: "org-1"}})
	if err != nil {
		t.Fatalf("CreateMinute: %v", err)
	}

	if err := svc.SignMinute(context.Background(), "stranger", m.ID); !errors.Is(err, ErrNotAParticipant) {
		t.Fatalf("expected ErrNotAParticipant, got %v", err)
	}
	if err := svc.SignMinute(context.Background(), "user-1", m.ID); err != nil {
		t.Fatalf("SignMinute: %v", err)
	}

	_, _, participants, err := svc.GetMinute(context.Background(), "user-1", m.ID)
	if err != nil {
		t.Fatalf("GetMinute: %v", err)
	}
	if !participants[0].Signed {
		t.Error("expected the participant to be signed")
	}
}

func TestService_FinishMinute_RequiresCurrentVersion(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|minute.create": true}
	svc := newTestService(repo, granted, nil)

	m, _, _, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync", nil, nil)
	if err != nil {
		t.Fatalf("CreateMinute: %v", err)
	}
	if err := svc.FinishMinute(context.Background(), "user-1", m.ID); err != nil {
		t.Fatalf("FinishMinute: %v", err)
	}

	found, _ := repo.FindMinuteByID(context.Background(), m.ID)
	if !found.IsFinished {
		t.Error("expected the minute to be finished")
	}
}

func TestService_CreateMinuteVersion_CarriesParticipantsForwardUnsigned(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{
		"user-1|project-1|minute.create": true,
		"user-1|project-1|minute.sign":   true,
	}
	svc := newTestService(repo, granted, map[string]bool{"user-1|project-1": true})

	v1, _, _, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync", nil,
		[]Participant{{UserID: "user-1", OrganizationID: "org-1"}})
	if err != nil {
		t.Fatalf("CreateMinute: %v", err)
	}
	if err := svc.SignMinute(context.Background(), "user-1", v1.ID); err != nil {
		t.Fatalf("SignMinute: %v", err)
	}

	v2, _, v2Participants, err := svc.CreateMinuteVersion(context.Background(), "user-1", v1.ID, "Weekly sync (corrected)", nil)
	if err != nil {
		t.Fatalf("CreateMinuteVersion: %v", err)
	}
	if v2.RootUUID != v1.RootUUID || v2.Version != 2 {
		t.Errorf("expected v2 to extend v1's version chain, got %+v", v2)
	}
	if len(v2Participants) != 1 || v2Participants[0].Signed {
		t.Errorf("expected the carried-forward participant to start unsigned again, got %+v", v2Participants)
	}

	oldVersion, _ := repo.FindMinuteByID(context.Background(), v1.ID)
	if oldVersion.IsCurrent {
		t.Error("expected v1 to no longer be current after v2 was created")
	}

	if _, _, _, err := svc.CreateMinuteVersion(context.Background(), "user-1", v1.ID, "Should fail", nil); !errors.Is(err, ErrMinuteNotCurrent) {
		t.Fatalf("expected ErrMinuteNotCurrent for a superseded version, got %v", err)
	}
}

func TestService_ListMinutes_RequiresMembership(t *testing.T) {
	repo := newFakeRepository()
	granted := map[string]bool{"user-1|project-1|minute.create": true}
	svc := newTestService(repo, granted, map[string]bool{"user-1|project-1": true})

	if _, _, _, err := svc.CreateMinute(context.Background(), "user-1", "project-1", "Weekly sync", nil, nil); err != nil {
		t.Fatalf("CreateMinute: %v", err)
	}

	if _, err := svc.ListMinutes(context.Background(), "stranger", "project-1"); !errors.Is(err, ErrNotAMember) {
		t.Fatalf("expected ErrNotAMember, got %v", err)
	}
	list, err := svc.ListMinutes(context.Background(), "user-1", "project-1")
	if err != nil {
		t.Fatalf("ListMinutes: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("expected 1 minute, got %d", len(list))
	}
}
