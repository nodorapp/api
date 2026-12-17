package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/projects"
)

// newTestPool connects to TEST_DATABASE_URL (a real Postgres instance with
// the schema migration already applied). UpdateProject's SET clause is
// built dynamically per-call (see repository.go) — the highest-risk part
// of this module, worth testing against the real schema rather than a
// fake, the same reasoning sessions/postgres's own integration test uses.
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

	for _, table := range []string{"project_memberships", "projects", "project_categories", "organizations", "users"} {
		if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatalf("cleaning table %s: %v", table, err)
		}
	}

	return pool
}

func seedOrgAndUser(t *testing.T, pool *pgxpool.Pool) (orgID, userID string) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('Test Org') RETURNING id::text`,
	).Scan(&orgID); err != nil {
		t.Fatalf("seeding organization: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (firebase_uid, email, display_name) VALUES ($1, $2, 'Test User') RETURNING id::text`,
		"fb-"+orgID, orgID+"@example.com",
	).Scan(&userID); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	return orgID, userID
}

func TestRepository_UpdateProject_OnlyWritesFieldsMarked(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, userID := seedOrgAndUser(t, pool)

	investment := 5000.0
	started := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	created, err := repo.CreateProject(ctx, projects.Project{
		OrganizationID: orgID, Name: "Tower", Address: []byte(`{"city":"Madrid"}`),
		InvestmentAmount: &investment, StartedAt: &started, CreatedBy: userID,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// Rename only: address/investment_amount/started_at aren't named in
	// fields, so this must be the exact bug fix in question -- they have
	// to survive the update untouched, not get reset to {}/NULL.
	updated, err := repo.UpdateProject(ctx, created.ID, projects.Project{Name: "Tower II"}, projects.ProjectFields{})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if updated.Name != "Tower II" {
		t.Errorf("Name = %q, want Tower II", updated.Name)
	}
	assertSameAddress(t, updated.Address, []byte(`{"city":"Madrid"}`))
	if updated.InvestmentAmount == nil || *updated.InvestmentAmount != 5000.0 {
		t.Errorf("InvestmentAmount = %v, want untouched at 5000", updated.InvestmentAmount)
	}
	if updated.StartedAt == nil || !updated.StartedAt.Equal(started) {
		t.Errorf("StartedAt = %v, want untouched at %v", updated.StartedAt, started)
	}

	// Now clear just the address by naming it in fields -- investment_amount
	// and started_at, still unnamed, must still be untouched.
	cleared, err := repo.UpdateProject(ctx, created.ID, projects.Project{Name: "Tower II"}, projects.ProjectFields{Address: true})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	assertSameAddress(t, cleared.Address, []byte(`{}`))
	if cleared.InvestmentAmount == nil || *cleared.InvestmentAmount != 5000.0 {
		t.Errorf("InvestmentAmount = %v, want still untouched at 5000", cleared.InvestmentAmount)
	}
	if cleared.StartedAt == nil || !cleared.StartedAt.Equal(started) {
		t.Errorf("StartedAt = %v, want still untouched at %v", cleared.StartedAt, started)
	}

	// Finally clear started_at explicitly by naming it with a nil value.
	dateCleared, err := repo.UpdateProject(ctx, created.ID, projects.Project{Name: "Tower II"}, projects.ProjectFields{StartedAt: true})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if dateCleared.StartedAt != nil {
		t.Errorf("StartedAt = %v, want cleared", dateCleared.StartedAt)
	}
	if dateCleared.InvestmentAmount == nil || *dateCleared.InvestmentAmount != 5000.0 {
		t.Errorf("InvestmentAmount = %v, want still untouched at 5000", dateCleared.InvestmentAmount)
	}
}

// TestRepository_ListMemberships_ExcludesInactiveMembers guards a real bug:
// the query used to have no is_active filter at all, so a removed member
// would linger in the list forever (and projects.Service's "don't remove
// the project's last member" guard, which counts this list, would have
// been fooled by it).
func TestRepository_ListMemberships_ExcludesInactiveMembers(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, creatorID := seedOrgAndUser(t, pool)

	p, err := repo.CreateProject(ctx, projects.Project{OrganizationID: orgID, Name: "Tower", CreatedBy: creatorID})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	var secondUserID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (firebase_uid, email, display_name) VALUES ('fb-second', 'second@example.com', 'Second User') RETURNING id::text`,
	).Scan(&secondUserID); err != nil {
		t.Fatalf("seeding second user: %v", err)
	}
	var collaboratorRoleID string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'project' AND name = 'collaborator'`,
	).Scan(&collaboratorRoleID); err != nil {
		t.Fatalf("finding collaborator role: %v", err)
	}
	if _, err := repo.AddMembership(ctx, projects.Membership{
		ProjectID: p.ID, UserID: secondUserID, OrganizationID: orgID, RoleID: collaboratorRoleID,
	}); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}

	before, err := repo.ListMemberships(ctx, p.ID)
	if err != nil {
		t.Fatalf("ListMemberships: %v", err)
	}
	if len(before) != 2 {
		t.Fatalf("expected 2 active memberships before removal, got %d", len(before))
	}

	if err := repo.DeactivateMembership(ctx, p.ID, secondUserID, creatorID); err != nil {
		t.Fatalf("DeactivateMembership: %v", err)
	}

	after, err := repo.ListMemberships(ctx, p.ID)
	if err != nil {
		t.Fatalf("ListMemberships: %v", err)
	}
	if len(after) != 1 || after[0].UserID != creatorID {
		t.Fatalf("expected only the creator's membership after removal, got %+v", after)
	}
}

// TestRepository_AddMembership_ReactivatesARemovedMember guards a real bug:
// project_memberships has UNIQUE(project_id, user_id) with no partial-active
// exception, so a plain INSERT would permanently collide once a member had
// ever been removed, blocking them from ever rejoining the project.
func TestRepository_AddMembership_ReactivatesARemovedMember(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, creatorID := seedOrgAndUser(t, pool)

	p, err := repo.CreateProject(ctx, projects.Project{OrganizationID: orgID, Name: "Tower", CreatedBy: creatorID})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	var secondUserID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (firebase_uid, email, display_name) VALUES ('fb-second', 'second@example.com', 'Second User') RETURNING id::text`,
	).Scan(&secondUserID); err != nil {
		t.Fatalf("seeding second user: %v", err)
	}
	var collaboratorRoleID, inspectorRoleID string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'project' AND name = 'collaborator'`,
	).Scan(&collaboratorRoleID); err != nil {
		t.Fatalf("finding collaborator role: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'project' AND name = 'inspector'`,
	).Scan(&inspectorRoleID); err != nil {
		t.Fatalf("finding inspector role: %v", err)
	}

	if _, err := repo.AddMembership(ctx, projects.Membership{
		ProjectID: p.ID, UserID: secondUserID, OrganizationID: orgID, RoleID: collaboratorRoleID,
	}); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if err := repo.DeactivateMembership(ctx, p.ID, secondUserID, creatorID); err != nil {
		t.Fatalf("DeactivateMembership: %v", err)
	}

	// Re-adding with a different role must succeed (not ErrAlreadyMember)
	// and must actually reactivate with that new role, not the stale one.
	reactivated, err := repo.AddMembership(ctx, projects.Membership{
		ProjectID: p.ID, UserID: secondUserID, OrganizationID: orgID, RoleID: inspectorRoleID,
	})
	if err != nil {
		t.Fatalf("AddMembership (re-add): %v", err)
	}
	if !reactivated.IsActive {
		t.Error("expected the reactivated membership to be active")
	}
	if reactivated.RoleID != inspectorRoleID {
		t.Errorf("RoleID = %q, want %q (the new role, not the stale one)", reactivated.RoleID, inspectorRoleID)
	}

	found, err := repo.FindMembership(ctx, p.ID, secondUserID)
	if err != nil {
		t.Fatalf("FindMembership: %v", err)
	}
	if !found.IsActive {
		t.Error("expected FindMembership to see the reactivated membership as active")
	}
}

// TestRepository_AddMembership_RefusesWhenAlreadyActive guards the other
// side of the same upsert: a conflict on an already-active row must still
// be reported as ErrAlreadyMember, not silently reapplied.
func TestRepository_AddMembership_RefusesWhenAlreadyActive(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, creatorID := seedOrgAndUser(t, pool)

	p, err := repo.CreateProject(ctx, projects.Project{OrganizationID: orgID, Name: "Tower", CreatedBy: creatorID})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	var collaboratorRoleID string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'project' AND name = 'collaborator'`,
	).Scan(&collaboratorRoleID); err != nil {
		t.Fatalf("finding collaborator role: %v", err)
	}

	_, err = repo.AddMembership(ctx, projects.Membership{
		ProjectID: p.ID, UserID: creatorID, OrganizationID: orgID, RoleID: collaboratorRoleID,
	})
	if !errors.Is(err, projects.ErrAlreadyMember) {
		t.Fatalf("AddMembership error = %v, want ErrAlreadyMember", err)
	}
}

func TestRepository_ProjectCategories_CreateListAndAssignToProject(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, userID := seedOrgAndUser(t, pool)

	created, err := repo.CreateProjectCategory(ctx, projects.ProjectCategory{Label: "Mining", SortOrder: 1})
	if err != nil {
		t.Fatalf("CreateProjectCategory: %v", err)
	}

	list, err := repo.ListProjectCategories(ctx)
	if err != nil {
		t.Fatalf("ListProjectCategories: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].Label != "Mining" {
		t.Fatalf("ListProjectCategories = %v, want just the created category", list)
	}

	p, err := repo.CreateProject(ctx, projects.Project{
		OrganizationID: orgID, Name: "Pit", CategoryID: &created.ID, CreatedBy: userID,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if p.CategoryID == nil || *p.CategoryID != created.ID {
		t.Fatalf("created project's CategoryID = %v, want %s", p.CategoryID, created.ID)
	}

	fetched, err := repo.FindProjectByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("FindProjectByID: %v", err)
	}
	if fetched.CategoryID == nil || *fetched.CategoryID != created.ID {
		t.Fatalf("fetched project's CategoryID = %v, want %s", fetched.CategoryID, created.ID)
	}
}

func TestRepository_DeleteProjectCategory_RefusesWhileInUse(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, userID := seedOrgAndUser(t, pool)

	created, err := repo.CreateProjectCategory(ctx, projects.ProjectCategory{Label: "Mining", SortOrder: 1})
	if err != nil {
		t.Fatalf("CreateProjectCategory: %v", err)
	}
	if _, err := repo.CreateProject(ctx, projects.Project{
		OrganizationID: orgID, Name: "Pit", CategoryID: &created.ID, CreatedBy: userID,
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if err := repo.DeleteProjectCategory(ctx, created.ID); !errors.Is(err, projects.ErrCategoryInUse) {
		t.Fatalf("DeleteProjectCategory error = %v, want ErrCategoryInUse", err)
	}
}

func TestRepository_UpdateProject_WritesCategoryIDWhenMarked(t *testing.T) {
	pool := newTestPool(t)
	repo := NewRepository(pool)
	ctx := context.Background()
	orgID, userID := seedOrgAndUser(t, pool)

	created, err := repo.CreateProjectCategory(ctx, projects.ProjectCategory{Label: "Mining", SortOrder: 1})
	if err != nil {
		t.Fatalf("CreateProjectCategory: %v", err)
	}
	p, err := repo.CreateProject(ctx, projects.Project{OrganizationID: orgID, Name: "Pit", CreatedBy: userID})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	updated, err := repo.UpdateProject(ctx, p.ID, projects.Project{Name: "Pit", CategoryID: &created.ID}, projects.ProjectFields{CategoryID: true})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if updated.CategoryID == nil || *updated.CategoryID != created.ID {
		t.Fatalf("updated project's CategoryID = %v, want %s", updated.CategoryID, created.ID)
	}
}

// assertSameAddress compares decoded JSON rather than raw bytes: Postgres
// reformats jsonb (e.g. a space after each colon), so a literal byte
// comparison against what was inserted would fail even when the content
// is identical.
func assertSameAddress(t *testing.T, got, want []byte) {
	t.Helper()
	var gotVal, wantVal any
	if err := json.Unmarshal(got, &gotVal); err != nil {
		t.Fatalf("decoding got address %q: %v", got, err)
	}
	if err := json.Unmarshal(want, &wantVal); err != nil {
		t.Fatalf("decoding want address %q: %v", want, err)
	}
	gotJSON, _ := json.Marshal(gotVal)
	wantJSON, _ := json.Marshal(wantVal)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("Address = %s, want %s", gotJSON, wantJSON)
	}
}
