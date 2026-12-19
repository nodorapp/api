package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/sessions"
)

// newTestPool connects to TEST_DATABASE_URL (a real Postgres instance with
// the schema migration already applied). This is a real integration test,
// not a fake-based one: the SQL in this package is the highest-risk part of
// the sessions module, so it's tested against the actual schema.
func newTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping Postgres integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)

	// Start each test from a clean slate.
	for _, table := range []string{"device_push_tokens", "sessions", "users"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatalf("cleaning table %s: %v", table, err)
		}
	}

	return pool
}

func TestRepository_FindOrCreateUserByFirebaseUID(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()

	id1, wasCreated1, wasReactivated1, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "https://example.com/first.jpg")
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	if id1 == "" {
		t.Fatal("expected a non-empty user id")
	}
	if !wasCreated1 {
		t.Error("first call for a new firebase uid: wasCreated = false, want true")
	}
	if wasReactivated1 {
		t.Error("a brand-new row has nothing to reactivate: wasReactivated = true, want false")
	}
	if got := avatarURLFor(ctx, t, pool, id1); got != "https://example.com/first.jpg" {
		t.Errorf("avatar url after signup = %q, want the picture claim from the first login", got)
	}

	// Re-login with an updated Google profile picture — the stored avatar
	// must follow, not stay stuck at whatever it was on first login.
	id2, wasCreated2, wasReactivated2, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "https://example.com/updated.jpg")
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if id1 != id2 {
		t.Errorf("same firebase uid returned different user ids: %s vs %s", id1, id2)
	}
	if wasCreated2 {
		t.Error("second call for an already-known firebase uid: wasCreated = true, want false")
	}
	if wasReactivated2 {
		t.Error("an ordinary (non-deleted) re-login: wasReactivated = true, want false")
	}
	if got := avatarURLFor(ctx, t, pool, id2); got != "https://example.com/updated.jpg" {
		t.Errorf("avatar url after re-login = %q, want the updated picture claim", got)
	}
}

// TestRepository_FindOrCreateUserByFirebaseUID_ReactivatesDeletedAccount
// exercises ADR-0042's grace-period reactivation at the SQL level: a row
// with deleted_at set gets it cleared, and wasReactivated reports that it
// happened, in the same upsert as an ordinary login.
func TestRepository_FindOrCreateUserByFirebaseUID_ReactivatesDeletedAccount(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()

	userID, _, _, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "")
	if err != nil {
		t.Fatalf("creating user: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET deleted_at = now() WHERE id = $1`, userID); err != nil {
		t.Fatalf("soft-deleting user: %v", err)
	}

	id, wasCreated, wasReactivated, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "")
	if err != nil {
		t.Fatalf("reactivating login: %v", err)
	}
	if id != userID {
		t.Errorf("reactivating login returned a different user id: %s, want %s", id, userID)
	}
	if wasCreated {
		t.Error("reactivating an existing row: wasCreated = true, want false")
	}
	if !wasReactivated {
		t.Error("logging in on a deleted_at row: wasReactivated = false, want true")
	}

	var deletedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT deleted_at FROM users WHERE id = $1`, userID).Scan(&deletedAt); err != nil {
		t.Fatalf("querying deleted_at: %v", err)
	}
	if deletedAt != nil {
		t.Errorf("deleted_at after reactivation = %v, want NULL", deletedAt)
	}
}

func avatarURLFor(ctx context.Context, t *testing.T, pool *pgxpool.Pool, userID string) string {
	t.Helper()
	var avatarURL string
	if err := pool.QueryRow(ctx, `SELECT coalesce(avatar_url, '') FROM users WHERE id = $1`, userID).Scan(&avatarURL); err != nil {
		t.Fatalf("querying avatar_url: %v", err)
	}
	return avatarURL
}

func TestRepository_SessionLifecycle(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()

	userID, _, _, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "")
	if err != nil {
		t.Fatalf("creating user: %v", err)
	}

	session, err := repo.CreateSession(ctx, sessions.NewSession{
		UserID:           userID,
		DeviceID:         "device-1",
		DeviceName:       "Pixel",
		Platform:         "android",
		RefreshTokenHash: "hash-v1",
		IPAddress:        "1.2.3.4",
	})
	if err != nil {
		t.Fatalf("creating session: %v", err)
	}
	if session.DeviceName != "Pixel" || session.IPAddress != "1.2.3.4" {
		t.Errorf("unexpected session fields: %+v", session)
	}

	// Re-login on the same device must reuse the row (ADR-0022), not error
	// on the (user_id, device_id) unique constraint.
	again, err := repo.CreateSession(ctx, sessions.NewSession{
		UserID:           userID,
		DeviceID:         "device-1",
		DeviceName:       "Pixel",
		Platform:         "android",
		RefreshTokenHash: "hash-v2",
		IPAddress:        "1.2.3.4",
	})
	if err != nil {
		t.Fatalf("re-logging in on the same device: %v", err)
	}
	if again.ID != session.ID {
		t.Errorf("re-login on the same device created a new row: %s vs %s", again.ID, session.ID)
	}

	found, err := repo.FindActiveSessionByRefreshHash(ctx, "hash-v2")
	if err != nil {
		t.Fatalf("finding by current hash: %v", err)
	}
	if found.ID != session.ID {
		t.Errorf("found wrong session: %+v", found)
	}

	if _, err := repo.FindActiveSessionByRefreshHash(ctx, "hash-v1"); err != sessions.ErrInvalidRefreshToken {
		t.Errorf("stale hash should no longer resolve, got err=%v", err)
	}

	if err := repo.RotateSession(ctx, session.ID, "hash-v3"); err != nil {
		t.Fatalf("rotating session: %v", err)
	}
	if _, err := repo.FindActiveSessionByRefreshHash(ctx, "hash-v3"); err != nil {
		t.Fatalf("finding by rotated hash: %v", err)
	}

	if err := repo.RevokeSession(ctx, session.ID); err != nil {
		t.Fatalf("revoking session: %v", err)
	}
	if _, err := repo.FindActiveSessionByRefreshHash(ctx, "hash-v3"); err != sessions.ErrInvalidRefreshToken {
		t.Errorf("revoked session should not be found as active, got err=%v", err)
	}

	active, err := repo.ListActiveSessionsByUser(ctx, userID)
	if err != nil {
		t.Fatalf("listing active sessions: %v", err)
	}
	if len(active) != 0 {
		t.Errorf("expected no active sessions after revoke, got %d", len(active))
	}
}

func TestRepository_DevicePushTokenUpsertDoesNotCollideAcrossDevices(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()

	user1, _, _, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-1", "a@example.com", "A", "")
	if err != nil {
		t.Fatalf("creating user1: %v", err)
	}
	user2, _, _, err := repo.FindOrCreateUserByFirebaseUID(ctx, "fb-2", "b@example.com", "B", "")
	if err != nil {
		t.Fatalf("creating user2: %v", err)
	}

	if err := repo.UpsertDevicePushToken(ctx, user1, "device-1", "fcm-token-1"); err != nil {
		t.Fatalf("upserting token for user1/device-1: %v", err)
	}
	// Same fcm_token value reused on a different device/user must not
	// collide — this is exactly the v0.1.3 bug ADR-0022 calls out.
	if err := repo.UpsertDevicePushToken(ctx, user2, "device-2", "fcm-token-1"); err != nil {
		t.Fatalf("upserting the same fcm token for a different user/device: %v", err)
	}

	if err := repo.DeleteDevicePushToken(ctx, user1, "device-1"); err != nil {
		t.Fatalf("deleting user1's push token: %v", err)
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM device_push_tokens WHERE user_id = $1::uuid", user2).Scan(&count); err != nil {
		t.Fatalf("counting user2's push tokens: %v", err)
	}
	if count != 1 {
		t.Errorf("deleting user1's push token should not affect user2's, got count=%d", count)
	}
}
