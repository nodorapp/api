// Package postgres is the Postgres adapter for the sessions module
// (ADR-0016): it implements sessions.Repository against the sessions,
// device_push_tokens, and users tables, and contains no business logic of
// its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/sessions"
)

const sessionColumns = `
	id::text, user_id::text, device_id, coalesce(device_name, ''),
	coalesce(platform, ''), refresh_token_hash, coalesce(host(ip_address), ''),
	last_used_at, created_at, revoked_at
`

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// FindOrCreateUserByFirebaseUID upserts a minimal users row for a Firebase
// UID. See the Repository interface doc in internal/sessions/ports.go for
// why this stays minimal. wasCreated is read off `xmax = 0`, Postgres's
// usual tell for "this row came from the INSERT branch, not the ON
// CONFLICT UPDATE one" — there's no separate SELECT-then-INSERT race to
// get this from otherwise. The `existing` CTE sees the row as it stood
// before this statement's own INSERT/UPDATE touched it, which is what
// lets wasReactivated report the *previous* deleted_at in the same
// round trip as the upsert that clears it (ADR-0042).
func (r *Repository) FindOrCreateUserByFirebaseUID(ctx context.Context, firebaseUID, email, displayName, avatarURL string) (userID string, wasCreated, wasReactivated bool, err error) {
	err = r.pool.QueryRow(ctx, `
		WITH existing AS (
			SELECT deleted_at FROM users WHERE firebase_uid = $1
		)
		INSERT INTO users (firebase_uid, email, display_name, avatar_url, last_login_at)
		VALUES ($1, $2, $3, nullif($4, ''), now())
		ON CONFLICT (firebase_uid) DO UPDATE SET
			avatar_url = nullif($4, ''), last_login_at = now(), deleted_at = NULL
		RETURNING id::text, (xmax = 0), (SELECT deleted_at FROM existing) IS NOT NULL
	`, firebaseUID, email, displayName, avatarURL).Scan(&userID, &wasCreated, &wasReactivated)
	if err != nil {
		return "", false, false, fmt.Errorf("upserting user: %w", err)
	}
	return userID, wasCreated, wasReactivated, nil
}

// CreateSession creates a new session for a device, or refreshes it in
// place if that (user_id, device_id) pair already has one — re-logging in
// on a known device is not a conflict (ADR-0022), including un-revoking it.
func (r *Repository) CreateSession(ctx context.Context, s sessions.NewSession) (sessions.Session, error) {
	var out sessions.Session
	err := r.pool.QueryRow(ctx, `
		INSERT INTO sessions (user_id, device_id, device_name, platform, refresh_token_hash, ip_address)
		VALUES ($1, $2, $3, $4, $5, nullif($6, '')::inet)
		ON CONFLICT (user_id, device_id) DO UPDATE SET
			device_name = EXCLUDED.device_name,
			platform = EXCLUDED.platform,
			refresh_token_hash = EXCLUDED.refresh_token_hash,
			ip_address = EXCLUDED.ip_address,
			last_used_at = now(),
			revoked_at = NULL
		RETURNING `+sessionColumns,
		s.UserID, s.DeviceID, s.DeviceName, s.Platform, s.RefreshTokenHash, s.IPAddress,
	).Scan(&out.ID, &out.UserID, &out.DeviceID, &out.DeviceName, &out.Platform,
		&out.RefreshTokenHash, &out.IPAddress, &out.LastUsedAt, &out.CreatedAt, &out.RevokedAt)
	if err != nil {
		return sessions.Session{}, fmt.Errorf("creating session: %w", err)
	}
	return out, nil
}

func (r *Repository) FindActiveSessionByRefreshHash(ctx context.Context, refreshHash string) (sessions.Session, error) {
	var out sessions.Session
	err := r.pool.QueryRow(ctx, `
		SELECT `+sessionColumns+`
		FROM sessions
		WHERE refresh_token_hash = $1 AND revoked_at IS NULL
	`, refreshHash).Scan(&out.ID, &out.UserID, &out.DeviceID, &out.DeviceName, &out.Platform,
		&out.RefreshTokenHash, &out.IPAddress, &out.LastUsedAt, &out.CreatedAt, &out.RevokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sessions.Session{}, sessions.ErrInvalidRefreshToken
		}
		return sessions.Session{}, fmt.Errorf("finding session: %w", err)
	}
	return out, nil
}

func (r *Repository) RotateSession(ctx context.Context, sessionID, newRefreshHash string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE sessions SET refresh_token_hash = $2, last_used_at = now()
		WHERE id = $1 AND revoked_at IS NULL
	`, sessionID, newRefreshHash)
	if err != nil {
		return fmt.Errorf("rotating session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sessions.ErrSessionNotFound
	}
	return nil
}

func (r *Repository) RevokeSession(ctx context.Context, sessionID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1`, sessionID)
	if err != nil {
		return fmt.Errorf("revoking session: %w", err)
	}
	return nil
}

// RevokeAllSessions revokes every one of userID's sessions, active or not
// — used by account deletion (ADR-0042) to force a logout on every device
// in one step, rather than one RevokeSession call per session.
func (r *Repository) RevokeAllSessions(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID)
	if err != nil {
		return fmt.Errorf("revoking all sessions: %w", err)
	}
	return nil
}

func (r *Repository) FindSessionByID(ctx context.Context, sessionID string) (sessions.Session, error) {
	var out sessions.Session
	err := r.pool.QueryRow(ctx, `
		SELECT `+sessionColumns+`
		FROM sessions WHERE id = $1
	`, sessionID).Scan(&out.ID, &out.UserID, &out.DeviceID, &out.DeviceName, &out.Platform,
		&out.RefreshTokenHash, &out.IPAddress, &out.LastUsedAt, &out.CreatedAt, &out.RevokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sessions.Session{}, sessions.ErrSessionNotFound
		}
		return sessions.Session{}, fmt.Errorf("finding session: %w", err)
	}
	return out, nil
}

func (r *Repository) ListActiveSessionsByUser(ctx context.Context, userID string) ([]sessions.Session, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+sessionColumns+`
		FROM sessions WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY last_used_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}
	defer rows.Close()

	var out []sessions.Session
	for rows.Next() {
		var s sessions.Session
		if err := rows.Scan(&s.ID, &s.UserID, &s.DeviceID, &s.DeviceName, &s.Platform,
			&s.RefreshTokenHash, &s.IPAddress, &s.LastUsedAt, &s.CreatedAt, &s.RevokedAt); err != nil {
			return nil, fmt.Errorf("scanning session: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertDevicePushToken(ctx context.Context, userID, deviceID, fcmToken string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO device_push_tokens (user_id, device_id, fcm_token)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, device_id) DO UPDATE SET fcm_token = EXCLUDED.fcm_token, updated_at = now()
	`, userID, deviceID, fcmToken)
	if err != nil {
		return fmt.Errorf("upserting device push token: %w", err)
	}
	return nil
}

func (r *Repository) DeleteDevicePushToken(ctx context.Context, userID, deviceID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM device_push_tokens WHERE user_id = $1 AND device_id = $2`, userID, deviceID)
	if err != nil {
		return fmt.Errorf("deleting device push token: %w", err)
	}
	return nil
}
