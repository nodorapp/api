// Package postgres is the Postgres adapter for the sync module
// (ADR-0016): it implements sync.Repository against sync_mutations,
// sync_sessions, and a cross-cutting read-only pull query over
// projects, project_progress_snapshots, observations, documents,
// checklists, and minutes — the generic pull feed inherently needs
// visibility across every pullable aggregate, the same bounded exception
// already made for billing's entitlements engine
// (internal/billing/postgres).
package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/sync"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) FindMutation(ctx context.Context, userID, idempotencyKey string) (string, bool, error) {
	var serverID *string
	err := r.pool.QueryRow(ctx, `
		SELECT server_id::text FROM sync_mutations WHERE user_id = $1::uuid AND idempotency_key = $2
	`, userID, idempotencyKey).Scan(&serverID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return "", false, nil
		}
		return "", false, fmt.Errorf("finding sync mutation: %w", err)
	}
	if serverID == nil {
		return "", true, nil
	}
	return *serverID, true, nil
}

func (r *Repository) RecordMutation(ctx context.Context, userID, idempotencyKey, entityType, serverID string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO sync_mutations (user_id, idempotency_key, entity_type, server_id)
		VALUES ($1::uuid, $2, $3, nullif($4, '')::uuid)
		ON CONFLICT (user_id, idempotency_key) DO NOTHING
	`, userID, idempotencyKey, entityType, serverID)
	if err != nil {
		return fmt.Errorf("recording sync mutation: %w", err)
	}
	return nil
}

func (r *Repository) CreateSyncSession(ctx context.Context, userID string, manifest []byte) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO sync_sessions (user_id, manifest) VALUES ($1::uuid, $2::jsonb) RETURNING id::text
	`, userID, manifest).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("creating sync session: %w", err)
	}
	return id, nil
}

func (r *Repository) CompleteSyncSession(ctx context.Context, sessionID, status string, processedUUIDs, failedUUIDs []string) error {
	processed, err := json.Marshal(nonNil(processedUUIDs))
	if err != nil {
		return fmt.Errorf("marshaling processed uuids: %w", err)
	}
	failed, err := json.Marshal(nonNil(failedUUIDs))
	if err != nil {
		return fmt.Errorf("marshaling failed uuids: %w", err)
	}
	_, err = r.pool.Exec(ctx, `
		UPDATE sync_sessions SET status = $2, processed_uuids = $3::jsonb, failed_uuids = $4::jsonb, completed_at = now()
		WHERE id = $1::uuid
	`, sessionID, status, processed, failed)
	if err != nil {
		return fmt.Errorf("completing sync session: %w", err)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Pull unions every pullable aggregate's rows with sync_seq > cursor,
// restricted to projectIDs, oldest first. Each table's row is folded
// into one JSON payload — a checklist's own fields, for example, not
// its items, which pull separately as "checklist" and
// "checklist_item_fill" mutations already keep the server's view of
// checklist_items current; a client reconstructs a checklist's current
// items from the checklist's id plus its own locally-applied fills,
// mirroring how it already tracked them offline before syncing.
func (r *Repository) Pull(ctx context.Context, projectIDs []string, cursor int64, limit int) (sync.PullPage, error) {
	rows, err := r.pool.Query(ctx, `
		WITH scope AS (SELECT unnest($1::uuid[]) AS project_id)
		SELECT 'project' AS entity_type, p.id::text, p.sync_seq,
			jsonb_build_object('id', p.id, 'organization_id', p.organization_id, 'name', p.name,
				'address', p.address, 'latitude', p.latitude, 'longitude', p.longitude,
				'investment_amount', p.investment_amount, 'surface_area', p.surface_area,
				'location_recorded_at', p.location_recorded_at, 'location_recorded_by', p.location_recorded_by,
				'is_finished', p.is_finished, 'created_at', p.created_at) AS payload
		FROM projects p
		WHERE p.sync_seq > $2 AND p.id IN (SELECT project_id FROM scope)

		UNION ALL

		SELECT 'project_progress_snapshot', s.id::text, s.sync_seq,
			jsonb_build_object('id', s.id, 'project_id', s.project_id,
				'recorded_on', s.recorded_on, 'percent', s.percent)
		FROM project_progress_snapshots s
		WHERE s.sync_seq > $2 AND s.project_id IN (SELECT project_id FROM scope)

		UNION ALL

		SELECT 'observation', o.id::text, o.sync_seq,
			jsonb_build_object('id', o.id, 'project_id', o.project_id, 'kind', o.kind, 'comment', o.comment,
				'status', o.status, 'created_at', o.created_at)
		FROM observations o
		WHERE o.sync_seq > $2 AND o.project_id IN (SELECT project_id FROM scope)

		UNION ALL

		SELECT 'document', d.id::text, d.sync_seq,
			jsonb_build_object('id', d.id, 'project_id', d.project_id, 'title', d.title,
				'category', d.category, 'created_at', d.created_at)
		FROM documents d
		WHERE d.sync_seq > $2 AND d.project_id IN (SELECT project_id FROM scope)

		UNION ALL

		SELECT 'checklist', c.id::text, c.sync_seq,
			jsonb_build_object('id', c.id, 'project_id', c.project_id, 'checklist_template_id', c.checklist_template_id,
				'version', c.version, 'is_current', c.is_current, 'location', c.location,
				'is_finished', c.is_finished, 'created_at', c.created_at)
		FROM checklists c
		WHERE c.sync_seq > $2 AND c.project_id IN (SELECT project_id FROM scope)

		UNION ALL

		SELECT 'minute', m.id::text, m.sync_seq,
			jsonb_build_object('id', m.id, 'project_id', m.project_id, 'topic', m.topic,
				'version', m.version, 'is_current', m.is_current, 'is_finished', m.is_finished, 'created_at', m.created_at)
		FROM minutes m
		WHERE m.sync_seq > $2 AND m.project_id IN (SELECT project_id FROM scope)

		ORDER BY sync_seq ASC
		LIMIT $3
	`, projectIDs, cursor, limit)
	if err != nil {
		return sync.PullPage{}, fmt.Errorf("pulling changes: %w", err)
	}
	defer rows.Close()

	page := sync.PullPage{NextCursor: cursor}
	for rows.Next() {
		var e sync.Entity
		if err := rows.Scan(&e.EntityType, &e.ID, &e.SyncSeq, &e.Payload); err != nil {
			return sync.PullPage{}, fmt.Errorf("scanning pulled entity: %w", err)
		}
		page.Entities = append(page.Entities, e)
		if e.SyncSeq > page.NextCursor {
			page.NextCursor = e.SyncSeq
		}
	}
	return page, rows.Err()
}
