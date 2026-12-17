package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/billing"
)

// newTestPool connects to TEST_DATABASE_URL (a real Postgres instance with
// the schema migration already applied, plans included — see migration
// 00004's seed). IncrementUsage's distribution logic across one or more
// usage_counters rows is the highest-risk part of this module, worth
// testing against the real schema rather than a fake, the same reasoning
// sessions/postgres's and projects/postgres's own integration tests use.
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

	for _, table := range []string{"usage_counters", "subscriptions", "organizations", "users"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatalf("cleaning table %s: %v", table, err)
		}
	}

	return pool
}

func seedOrg(t *testing.T, pool *pgxpool.Pool) (orgID string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO organizations (name) VALUES ('Test Org') RETURNING id::text`,
	).Scan(&orgID); err != nil {
		t.Fatalf("seeding organization: %v", err)
	}
	return orgID
}

func TestRepository_IncrementUsage_IncrementsThenDecrementsASingleGrant(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID := seedOrg(t, pool)

	plan, err := repo.FindPlanBySlug(ctx, "free")
	if err != nil {
		t.Fatalf("FindPlanBySlug: %v", err)
	}
	if _, err := repo.UpsertSubscription(ctx, billing.Subscription{OrganizationID: orgID, PlanID: plan.ID, Status: billing.SubscriptionStatusActive}); err != nil {
		t.Fatalf("UpsertSubscription: %v", err)
	}

	if err := repo.IncrementUsage(ctx, orgID, billing.AssetTypeProject, 1); err != nil {
		t.Fatalf("IncrementUsage(+1): %v", err)
	}
	amount, used, err := repo.SumUsageCounters(ctx, orgID, billing.AssetTypeProject)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if amount != 1 || used != 1 {
		t.Fatalf("after +1: amount=%d used=%d, want amount=1 used=1 (free plan's projects_limit)", amount, used)
	}

	if err := repo.IncrementUsage(ctx, orgID, billing.AssetTypeProject, -1); err != nil {
		t.Fatalf("IncrementUsage(-1): %v", err)
	}
	_, used, err = repo.SumUsageCounters(ctx, orgID, billing.AssetTypeProject)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if used != 0 {
		t.Fatalf("after -1: used=%d, want 0", used)
	}
}

// TestRepository_IncrementUsage_StorageTrackedInBytes proves the free
// plan's storage_limit_gb=1 seeds a baseline of 1<<30 bytes, not 1 — the
// unit a per-photo increment (a few MB) actually has to move for the
// counter to ever change at all (see usageCounterAmount's comment).
func TestRepository_IncrementUsage_StorageTrackedInBytes(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID := seedOrg(t, pool)

	plan, err := repo.FindPlanBySlug(ctx, "free")
	if err != nil {
		t.Fatalf("FindPlanBySlug: %v", err)
	}
	if _, err := repo.UpsertSubscription(ctx, billing.Subscription{OrganizationID: orgID, PlanID: plan.ID, Status: billing.SubscriptionStatusActive}); err != nil {
		t.Fatalf("UpsertSubscription: %v", err)
	}

	amount, _, err := repo.SumUsageCounters(ctx, orgID, billing.AssetTypeStorageGB)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if amount != bytesPerGB {
		t.Fatalf("amount = %d, want %d (1 GB in bytes)", amount, bytesPerGB)
	}

	const photoSizeBytes = 4 * 1024 * 1024 // 4 MB
	if err := repo.IncrementUsage(ctx, orgID, billing.AssetTypeStorageGB, photoSizeBytes); err != nil {
		t.Fatalf("IncrementUsage: %v", err)
	}
	_, used, err := repo.SumUsageCounters(ctx, orgID, billing.AssetTypeStorageGB)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if used != photoSizeBytes {
		t.Fatalf("used = %d, want %d — a GB-rounded counter would stay 0 forever", used, photoSizeBytes)
	}
}

// TestRepository_IncrementUsage_DecrementDrainsAFullGrantFirst covers the
// multi-grant case a single free-plan org never exercises: a base grant
// already at capacity plus an add-on grant with room. The increment path
// correctly skips the full base grant and fills the add-on; a decrement
// has no such "which grant absorbed this unit" record to consult, so it
// must instead drain whichever grant actually shows used > 0 — here,
// draining the full base grant first is what frees real room back up.
func TestRepository_IncrementUsage_DecrementDrainsAFullGrantFirst(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID := seedOrg(t, pool)

	plan, err := repo.FindPlanBySlug(ctx, "free")
	if err != nil {
		t.Fatalf("FindPlanBySlug: %v", err)
	}
	if _, err := repo.UpsertSubscription(ctx, billing.Subscription{OrganizationID: orgID, PlanID: plan.ID, Status: billing.SubscriptionStatusActive}); err != nil {
		t.Fatalf("UpsertSubscription: %v", err)
	}
	// Fill the free plan's base grant (projects_limit=1) to capacity, then
	// add a second, add-on grant with its own room — mirroring a storage
	// or project add-on purchase's own usage_counters row (PurchaseID set).
	if err := repo.IncrementUsage(ctx, orgID, billing.AssetTypeProject, 1); err != nil {
		t.Fatalf("filling base grant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO usage_counters (organization_id, asset_type, amount, used, purchase_id)
		VALUES ($1::uuid, $2, 2, 0, NULL)
	`, orgID, billing.AssetTypeProject); err != nil {
		t.Fatalf("seeding add-on grant: %v", err)
	}

	if err := repo.IncrementUsage(ctx, orgID, billing.AssetTypeProject, -1); err != nil {
		t.Fatalf("IncrementUsage(-1): %v", err)
	}
	amount, used, err := repo.SumUsageCounters(ctx, orgID, billing.AssetTypeProject)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if amount != 3 || used != 0 {
		t.Fatalf("amount=%d used=%d, want amount=3 used=0 (the full base grant drained, add-on grant untouched since it was already at 0)", amount, used)
	}
}
