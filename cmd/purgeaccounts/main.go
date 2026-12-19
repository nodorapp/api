// Command purgeaccounts is the standalone sweep ADR-0042 calls for:
// account deletion's grace period defers the actual cleanup (removing
// memberships, soft-deleting solely-owned organizations, anonymizing
// the user row) until 30 days after a DELETE /me request, and this is
// what finally does it, for every account whose grace period has
// lapsed as of the moment it runs.
//
// It is a one-shot CLI, not a long-running process: this repo has no
// existing scheduler/cron pattern to extend (see cmd/api's own doc
// comment and docker-compose.yml, both explicit that there's no
// production deployment infra here yet), so running this periodically
// is left to whatever actually operates the deployment — a host cron
// entry, a scheduled task, a CI pipeline — rather than guessed at here.
//
// Usage:
//
//	DATABASE_URL=... go run ./cmd/purgeaccounts
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/nodorapp/api/internal/organizations"
	orgspg "github.com/nodorapp/api/internal/organizations/postgres"
	"github.com/nodorapp/api/internal/platform/db"
)

func main() {
	if err := run(); err != nil {
		slog.Error("purge failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is not set (see .env)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	pool, err := db.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}
	defer pool.Close()

	// permissions/email/webBaseURL are never used by
	// PurgeExpiredDeletedAccounts (it checks no permission and sends
	// no email) — left nil/empty rather than standing up the rest of
	// this module's dependency graph for a sweep that never calls them.
	service := organizations.NewService(orgspg.NewRepository(pool), nil, nil, "")

	purged, err := service.PurgeExpiredDeletedAccounts(ctx)
	if err != nil {
		slog.Error("purge completed with errors", "purged", purged, "error", err)
		return err
	}
	slog.Info("purge completed", "purged", purged)
	return nil
}
