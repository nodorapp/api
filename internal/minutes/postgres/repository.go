// Package postgres is the Postgres adapter for the minutes module
// (ADR-0016): it implements minutes.Repository against the minutes,
// minute_points, and minute_participants tables, and contains no
// business logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/minutes"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const minuteColumns = `
	id::text, project_id::text, root_uuid::text, parent_id::text, version, is_current,
	topic, is_finished, is_archived, created_by::text, created_at
`

func scanMinute(row pgx.Row) (minutes.Minute, error) {
	var m minutes.Minute
	var parentID *string
	err := row.Scan(&m.ID, &m.ProjectID, &m.RootUUID, &parentID, &m.Version, &m.IsCurrent,
		&m.Topic, &m.IsFinished, &m.IsArchived, &m.CreatedBy, &m.CreatedAt)
	m.ParentID = parentID
	return m, err
}

func insertMinute(ctx context.Context, tx pgx.Tx, m minutes.Minute) (minutes.Minute, error) {
	row := tx.QueryRow(ctx, `
		INSERT INTO minutes (id, project_id, root_uuid, parent_id, version, is_current, topic, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+minuteColumns,
		m.ID, m.ProjectID, m.RootUUID, m.ParentID, m.Version, m.IsCurrent, m.Topic, m.CreatedBy)
	created, err := scanMinute(row)
	if err != nil {
		return minutes.Minute{}, fmt.Errorf("creating minute: %w", err)
	}
	return created, nil
}

func insertPoints(ctx context.Context, tx pgx.Tx, minuteID string, points []minutes.MinutePoint) ([]minutes.MinutePoint, error) {
	created := make([]minutes.MinutePoint, 0, len(points))
	for _, p := range points {
		row := tx.QueryRow(ctx, `
			INSERT INTO minute_points (minute_id, position, point, conclusion)
			VALUES ($1, $2, $3, NULLIF($4, ''))
			RETURNING id::text, minute_id::text, position, point, coalesce(conclusion, '')`,
			minuteID, p.Position, p.Point, p.Conclusion)
		var createdP minutes.MinutePoint
		if err := row.Scan(&createdP.ID, &createdP.MinuteID, &createdP.Position, &createdP.Point, &createdP.Conclusion); err != nil {
			return nil, fmt.Errorf("creating minute point: %w", err)
		}
		created = append(created, createdP)
	}
	return created, nil
}

func insertParticipants(ctx context.Context, tx pgx.Tx, minuteID string, participants []minutes.MinuteParticipant) ([]minutes.MinuteParticipant, error) {
	created := make([]minutes.MinuteParticipant, 0, len(participants))
	for _, p := range participants {
		row := tx.QueryRow(ctx, `
			WITH inserted AS (
				INSERT INTO minute_participants (minute_id, user_id, organization_id)
				VALUES ($1, $2, $3)
				RETURNING minute_id, user_id, organization_id, signed, signed_at
			)
			SELECT inserted.minute_id::text, inserted.user_id::text, u.email, u.display_name,
				inserted.organization_id::text, inserted.signed, inserted.signed_at
			FROM inserted JOIN users u ON u.id = inserted.user_id`,
			minuteID, p.UserID, p.OrganizationID)
		var createdP minutes.MinuteParticipant
		err := row.Scan(&createdP.MinuteID, &createdP.UserID, &createdP.UserEmail, &createdP.UserName,
			&createdP.OrganizationID, &createdP.Signed, &createdP.SignedAt)
		if err != nil {
			return nil, fmt.Errorf("creating minute participant: %w", err)
		}
		created = append(created, createdP)
	}
	return created, nil
}

func (r *Repository) CreateMinute(ctx context.Context, m minutes.Minute, points []minutes.MinutePoint, participants []minutes.MinuteParticipant) (minutes.Minute, []minutes.MinutePoint, []minutes.MinuteParticipant, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return minutes.Minute{}, nil, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	created, err := insertMinute(ctx, tx, m)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	createdPoints, err := insertPoints(ctx, tx, created.ID, points)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	createdParticipants, err := insertParticipants(ctx, tx, created.ID, participants)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return minutes.Minute{}, nil, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, createdPoints, createdParticipants, nil
}

func (r *Repository) FindMinuteByID(ctx context.Context, minuteID string) (minutes.Minute, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+minuteColumns+` FROM minutes WHERE id = $1`, minuteID)
	m, err := scanMinute(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return minutes.Minute{}, minutes.ErrMinuteNotFound
	}
	if err != nil {
		return minutes.Minute{}, fmt.Errorf("finding minute: %w", err)
	}
	return m, nil
}

func (r *Repository) ListMinutePoints(ctx context.Context, minuteID string) ([]minutes.MinutePoint, error) {
	rows, err := r.pool.Query(ctx, `SELECT id::text, minute_id::text, position, point, coalesce(conclusion, '') FROM minute_points WHERE minute_id = $1 ORDER BY position`, minuteID)
	if err != nil {
		return nil, fmt.Errorf("listing minute points: %w", err)
	}
	defer rows.Close()

	var list []minutes.MinutePoint
	for rows.Next() {
		var p minutes.MinutePoint
		if err := rows.Scan(&p.ID, &p.MinuteID, &p.Position, &p.Point, &p.Conclusion); err != nil {
			return nil, fmt.Errorf("scanning minute point: %w", err)
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *Repository) ListMinuteParticipants(ctx context.Context, minuteID string) ([]minutes.MinuteParticipant, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT mp.minute_id::text, mp.user_id::text, u.email, u.display_name,
			mp.organization_id::text, mp.signed, mp.signed_at
		FROM minute_participants mp JOIN users u ON u.id = mp.user_id
		WHERE mp.minute_id = $1`, minuteID)
	if err != nil {
		return nil, fmt.Errorf("listing minute participants: %w", err)
	}
	defer rows.Close()

	var list []minutes.MinuteParticipant
	for rows.Next() {
		var p minutes.MinuteParticipant
		if err := rows.Scan(&p.MinuteID, &p.UserID, &p.UserEmail, &p.UserName, &p.OrganizationID, &p.Signed, &p.SignedAt); err != nil {
			return nil, fmt.Errorf("scanning minute participant: %w", err)
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (r *Repository) ListMinutesByProject(ctx context.Context, projectID string) ([]minutes.Minute, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+minuteColumns+` FROM minutes WHERE project_id = $1 AND is_current ORDER BY created_at`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing minutes: %w", err)
	}
	defer rows.Close()

	var list []minutes.Minute
	for rows.Next() {
		m, err := scanMinute(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning minute: %w", err)
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts, err := r.countMinuteParticipants(ctx, minuteIDs(list))
	if err != nil {
		return nil, fmt.Errorf("counting minute participants: %w", err)
	}
	for i := range list {
		list[i].ParticipantCount = counts[list[i].ID]
	}
	return list, nil
}

func minuteIDs(list []minutes.Minute) []string {
	ids := make([]string, len(list))
	for i, m := range list {
		ids[i] = m.ID
	}
	return ids
}

// countMinuteParticipants returns each minute's participant count in one
// query — ListMinutesByProject's caller wants a per-minute count, not the
// N+1 queries looping ListMinuteParticipants would cost.
func (r *Repository) countMinuteParticipants(ctx context.Context, minuteIDs []string) (map[string]int, error) {
	counts := make(map[string]int, len(minuteIDs))
	if len(minuteIDs) == 0 {
		return counts, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT minute_id::text, count(*)
		FROM minute_participants
		WHERE minute_id::text = ANY($1)
		GROUP BY minute_id`, minuteIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}

func (r *Repository) FinishMinute(ctx context.Context, minuteID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE minutes SET is_finished = true WHERE id = $1`, minuteID)
	if err != nil {
		return fmt.Errorf("finishing minute: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return minutes.ErrMinuteNotFound
	}
	return nil
}

func (r *Repository) SignParticipant(ctx context.Context, minuteID, userID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE minute_participants SET signed = true, signed_at = now() WHERE minute_id = $1 AND user_id = $2`, minuteID, userID)
	if err != nil {
		return fmt.Errorf("signing minute: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return minutes.ErrNotAParticipant
	}
	return nil
}

func (r *Repository) CreateMinuteVersion(ctx context.Context, previous, next minutes.Minute, points []minutes.MinutePoint, participants []minutes.MinuteParticipant) (minutes.Minute, []minutes.MinutePoint, []minutes.MinuteParticipant, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return minutes.Minute{}, nil, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// idx_minutes_current is a unique index on root_uuid WHERE
	// is_current: the previous version has to stop being current before
	// the next one can start, even within this one transaction, or the
	// two rows briefly collide on that index.
	if _, err := tx.Exec(ctx, `UPDATE minutes SET is_current = false WHERE id = $1`, previous.ID); err != nil {
		return minutes.Minute{}, nil, nil, fmt.Errorf("superseding previous minute version: %w", err)
	}
	created, err := insertMinute(ctx, tx, next)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	createdPoints, err := insertPoints(ctx, tx, created.ID, points)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	createdParticipants, err := insertParticipants(ctx, tx, created.ID, participants)
	if err != nil {
		return minutes.Minute{}, nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return minutes.Minute{}, nil, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, createdPoints, createdParticipants, nil
}
