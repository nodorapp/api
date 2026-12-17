package minutes

import "time"

// Minute is a meeting record on a project, versioned the same way as
// checklists (ADR-0027): RootUUID ties every version together, ParentID
// points at the version it replaced, IsCurrent marks the live one. A new
// version carries the same participants forward, unsigned, since a
// changed record needs fresh signatures.
type Minute struct {
	ID         string
	ProjectID  string
	RootUUID   string
	ParentID   *string
	Version    int
	IsCurrent  bool
	Topic      string
	IsFinished bool
	IsArchived bool
	CreatedBy  string
	CreatedAt  time.Time
	// ParticipantCount is populated only by ListMinutesByProject, the
	// same way ChecklistTemplate.ItemCount is: that listing skips each
	// minute's full participants, so it needs a count computed
	// separately without shipping every participant. Every other path
	// returns real participants, so callers there should use
	// len(participants) instead of this.
	ParticipantCount int
}

type MinutePoint struct {
	ID         string
	MinuteID   string
	Position   int
	Point      string
	Conclusion string
}

// MinuteParticipant is one attendee named on a minute, who signs it
// individually (Signed/SignedAt) — not a project_memberships row: a
// participant need not still be a project member by the time the minute
// is read back.
type MinuteParticipant struct {
	MinuteID       string
	UserID         string
	UserEmail      string
	UserName       string
	OrganizationID string
	Signed         bool
	SignedAt       *time.Time
}
