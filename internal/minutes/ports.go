package minutes

import "context"

// ProjectPermissionChecker gates minute actions (minute.create,
// minute.sign). Implemented by rbac.Service.
type ProjectPermissionChecker interface {
	CheckProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error)
}

// ProjectMembershipChecker is the read gate for listing/viewing minutes.
// Implemented by projects.Service.
type ProjectMembershipChecker interface {
	IsProjectMember(ctx context.Context, userID, projectID string) (bool, error)
}

// Repository persists minutes, their points, and their participants.
// Implemented by internal/minutes/postgres.
type Repository interface {
	// CreateMinute inserts the minute and, in the same transaction, its
	// points and participants.
	CreateMinute(ctx context.Context, m Minute, points []MinutePoint, participants []MinuteParticipant) (Minute, []MinutePoint, []MinuteParticipant, error)
	FindMinuteByID(ctx context.Context, minuteID string) (Minute, error)
	ListMinutePoints(ctx context.Context, minuteID string) ([]MinutePoint, error)
	ListMinuteParticipants(ctx context.Context, minuteID string) ([]MinuteParticipant, error)
	ListMinutesByProject(ctx context.Context, projectID string) ([]Minute, error)
	FinishMinute(ctx context.Context, minuteID string) error
	// SignParticipant marks (minuteID, userID)'s participant row signed.
	// Returns ErrNotAParticipant if no such row exists.
	SignParticipant(ctx context.Context, minuteID, userID string) error
	// CreateMinuteVersion mirrors CreateMinute for the next version
	// (ADR-0027): new points as given, participants carried forward
	// fresh (unsigned), and the previous version's is_current flipped
	// off, all in one transaction.
	CreateMinuteVersion(ctx context.Context, previous Minute, next Minute, points []MinutePoint, participants []MinuteParticipant) (Minute, []MinutePoint, []MinuteParticipant, error)
}
