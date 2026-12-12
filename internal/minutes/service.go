package minutes

import (
	"context"
	"fmt"

	"github.com/nodorapp/api/internal/platform/idgen"
)

// Service is the minutes module's domain core (ADR-0016): meeting
// records on a project, versioned the same way as checklists (ADR-0027),
// with named participants who sign individually. It depends only on
// Repository and the checking ports, never on a concrete adapter.
//
// Permission mapping: the catalog has 'minute.create' and 'minute.sign',
// both project-scoped, and nothing else for minutes — so every mutating
// action but signing (creating, finishing, starting the next version)
// maps onto 'minute.create'.
type Service struct {
	repo    Repository
	perms   ProjectPermissionChecker
	members ProjectMembershipChecker
}

func NewService(repo Repository, perms ProjectPermissionChecker, members ProjectMembershipChecker) *Service {
	return &Service{repo: repo, perms: perms, members: members}
}

// Participant is a (userID, organizationID) pair naming a minute's
// attendee. organizationID is caller-supplied rather than resolved from
// the project's own memberships, matching how projects.AddMembership
// already takes a membership's organization_id directly from its caller
// rather than looking it up.
type Participant struct {
	UserID         string
	OrganizationID string
}

type PointInput struct {
	Point      string
	Conclusion string
}

func (s *Service) CreateMinute(ctx context.Context, userID, projectID, topic string, points []PointInput, participants []Participant) (Minute, []MinutePoint, []MinuteParticipant, error) {
	if err := s.requirePermission(ctx, userID, projectID, "minute.create"); err != nil {
		return Minute{}, nil, nil, err
	}

	id, err := idgen.NewV4()
	if err != nil {
		return Minute{}, nil, nil, fmt.Errorf("generating minute id: %w", err)
	}
	m := Minute{ID: id, ProjectID: projectID, RootUUID: id, Version: 1, IsCurrent: true, Topic: topic, CreatedBy: userID}
	return s.repo.CreateMinute(ctx, m, buildPoints(points), buildParticipants(participants))
}

func (s *Service) GetMinute(ctx context.Context, userID, minuteID string) (Minute, []MinutePoint, []MinuteParticipant, error) {
	m, err := s.repo.FindMinuteByID(ctx, minuteID)
	if err != nil {
		return Minute{}, nil, nil, err
	}
	if err := s.requireMembership(ctx, userID, m.ProjectID); err != nil {
		return Minute{}, nil, nil, err
	}
	points, err := s.repo.ListMinutePoints(ctx, minuteID)
	if err != nil {
		return Minute{}, nil, nil, err
	}
	participants, err := s.repo.ListMinuteParticipants(ctx, minuteID)
	if err != nil {
		return Minute{}, nil, nil, err
	}
	return m, points, participants, nil
}

func (s *Service) ListMinutes(ctx context.Context, userID, projectID string) ([]Minute, error) {
	if err := s.requireMembership(ctx, userID, projectID); err != nil {
		return nil, err
	}
	return s.repo.ListMinutesByProject(ctx, projectID)
}

func (s *Service) FinishMinute(ctx context.Context, userID, minuteID string) error {
	m, err := s.repo.FindMinuteByID(ctx, minuteID)
	if err != nil {
		return err
	}
	if err := s.requirePermission(ctx, userID, m.ProjectID, "minute.create"); err != nil {
		return err
	}
	if !m.IsCurrent {
		return ErrMinuteNotCurrent
	}
	if m.IsFinished {
		return ErrMinuteFinished
	}
	return s.repo.FinishMinute(ctx, minuteID)
}

// SignMinute records userID's signature as a named participant.
// 'minute.sign' is the only check — a signer need not have
// 'minute.create' — but they still have to be named on the minute, or
// there's nothing for them to sign.
func (s *Service) SignMinute(ctx context.Context, userID, minuteID string) error {
	m, err := s.repo.FindMinuteByID(ctx, minuteID)
	if err != nil {
		return err
	}
	if err := s.requirePermission(ctx, userID, m.ProjectID, "minute.sign"); err != nil {
		return err
	}
	if !m.IsCurrent {
		return ErrMinuteNotCurrent
	}
	return s.repo.SignParticipant(ctx, minuteID, userID)
}

// CreateMinuteVersion starts the minute's next version (e.g. a
// correction after the fact): new points, the same participants carried
// forward unsigned (a changed record needs fresh signatures), and the
// previous version's is_current flipped off (ADR-0027).
func (s *Service) CreateMinuteVersion(ctx context.Context, userID, minuteID, topic string, points []PointInput) (Minute, []MinutePoint, []MinuteParticipant, error) {
	previous, err := s.repo.FindMinuteByID(ctx, minuteID)
	if err != nil {
		return Minute{}, nil, nil, err
	}
	if err := s.requirePermission(ctx, userID, previous.ProjectID, "minute.create"); err != nil {
		return Minute{}, nil, nil, err
	}
	if !previous.IsCurrent {
		return Minute{}, nil, nil, ErrMinuteNotCurrent
	}

	previousParticipants, err := s.repo.ListMinuteParticipants(ctx, minuteID)
	if err != nil {
		return Minute{}, nil, nil, err
	}

	id, err := idgen.NewV4()
	if err != nil {
		return Minute{}, nil, nil, fmt.Errorf("generating minute id: %w", err)
	}
	next := previous
	next.ID, next.ParentID, next.Version = id, &previous.ID, previous.Version+1
	next.Topic, next.CreatedBy, next.IsFinished = topic, userID, false

	carried := make([]Participant, 0, len(previousParticipants))
	for _, p := range previousParticipants {
		carried = append(carried, Participant{UserID: p.UserID, OrganizationID: p.OrganizationID})
	}

	return s.repo.CreateMinuteVersion(ctx, previous, next, buildPoints(points), buildParticipants(carried))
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

func buildPoints(points []PointInput) []MinutePoint {
	out := make([]MinutePoint, 0, len(points))
	for i, p := range points {
		out = append(out, MinutePoint{Position: i + 1, Point: p.Point, Conclusion: p.Conclusion})
	}
	return out
}

func buildParticipants(participants []Participant) []MinuteParticipant {
	out := make([]MinuteParticipant, 0, len(participants))
	for _, p := range participants {
		out = append(out, MinuteParticipant{UserID: p.UserID, OrganizationID: p.OrganizationID})
	}
	return out
}
