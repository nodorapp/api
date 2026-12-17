// Package postgres is the Postgres adapter for the projects module
// (ADR-0016): it implements projects.Repository against the projects,
// project_progress_snapshots, project_organizations, and
// project_memberships tables, and contains no business logic of its own.
// Scope/ceiling-ownership invariants beyond ADR-0030's permission-subset
// check (enforced in projects.Service) are enforced by the schema's own
// triggers (ADR-0025); a rejection from one of those surfaces here as
// projects.ErrInvalidRoleOrScope.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/projects"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const projectColumns = `
	id::text, organization_id::text, name, coalesce(address, '{}'), latitude, longitude,
	investment_amount, surface_area, started_at, finished_at, is_finished,
	location_recorded_at, location_recorded_by::text, category_id::text,
	created_by::text, created_at, updated_at
`

func scanProject(row pgx.Row) (projects.Project, error) {
	var p projects.Project
	err := row.Scan(&p.ID, &p.OrganizationID, &p.Name, &p.Address, &p.Latitude, &p.Longitude,
		&p.InvestmentAmount, &p.SurfaceArea, &p.StartedAt, &p.FinishedAt, &p.IsFinished,
		&p.LocationRecordedAt, &p.LocationRecordedBy, &p.CategoryID,
		&p.CreatedBy, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// CreateProject inserts the project and, in the same transaction, gives
// its creator the project-scope system "manager" role — a project is
// never created with nobody able to act on it, the same pattern
// organizations.Repository.CreateOrganizationWithOwner uses.
func (r *Repository) CreateProject(ctx context.Context, p projects.Project) (projects.Project, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return projects.Project{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	address := p.Address
	if len(address) == 0 {
		address = []byte("{}")
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO projects (organization_id, name, address, latitude, longitude, investment_amount, surface_area, started_at, finished_at, category_id, created_by)
		VALUES ($1::uuid, $2, $3::jsonb, $4, $5, $6, $7, $8, $9, $10::uuid, $11::uuid)
		RETURNING `+projectColumns,
		p.OrganizationID, p.Name, address, p.Latitude, p.Longitude, p.InvestmentAmount, p.SurfaceArea, p.StartedAt, p.FinishedAt, p.CategoryID, p.CreatedBy,
	)
	out, err := scanProject(row)
	if err != nil {
		return projects.Project{}, fmt.Errorf("creating project: %w", err)
	}

	var managerRoleID string
	err = tx.QueryRow(ctx, `
		SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'project' AND name = 'manager'
	`).Scan(&managerRoleID)
	if err != nil {
		return projects.Project{}, fmt.Errorf("finding system manager role: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO project_memberships (project_id, user_id, organization_id, role_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid)
	`, out.ID, p.CreatedBy, p.OrganizationID, managerRoleID)
	if err != nil {
		return projects.Project{}, fmt.Errorf("creating creator membership: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return projects.Project{}, fmt.Errorf("committing transaction: %w", err)
	}
	return out, nil
}

func (r *Repository) FindProjectByID(ctx context.Context, projectID string) (projects.Project, error) {
	p, err := scanProject(r.pool.QueryRow(ctx, `
		SELECT `+projectColumns+` FROM projects WHERE id = $1::uuid AND deleted_at IS NULL
	`, projectID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.Project{}, projects.ErrProjectNotFound
		}
		return projects.Project{}, fmt.Errorf("finding project: %w", err)
	}
	return p, nil
}

// UpdateProject builds its SET clause from fields: name and is_finished
// are always written, and every other column is included only when fields
// marks it true. A column left out of the clause entirely keeps its
// current value — unlike binding it to NULL, which Postgres can't tell
// apart from "write NULL" once it's in the query, so the only way to
// actually leave a column alone is to not mention it at all.
func (r *Repository) UpdateProject(ctx context.Context, projectID string, p projects.Project, fields projects.ProjectFields) (projects.Project, error) {
	set := []string{"name = $2", "is_finished = $3"}
	args := []any{projectID, p.Name, p.IsFinished}

	add := func(column string, value any) {
		args = append(args, value)
		set = append(set, fmt.Sprintf("%s = $%d", column, len(args)))
	}

	if fields.Address {
		address := p.Address
		if len(address) == 0 {
			address = []byte("{}")
		}
		args = append(args, string(address))
		set = append(set, fmt.Sprintf("address = $%d::jsonb", len(args)))
	}
	if fields.Latitude {
		add("latitude", p.Latitude)
	}
	if fields.Longitude {
		add("longitude", p.Longitude)
	}
	if fields.InvestmentAmount {
		add("investment_amount", p.InvestmentAmount)
	}
	if fields.SurfaceArea {
		add("surface_area", p.SurfaceArea)
	}
	if fields.StartedAt {
		add("started_at", p.StartedAt)
	}
	if fields.FinishedAt {
		add("finished_at", p.FinishedAt)
	}
	if fields.CategoryID {
		args = append(args, p.CategoryID)
		set = append(set, fmt.Sprintf("category_id = $%d::uuid", len(args)))
	}

	out, err := scanProject(r.pool.QueryRow(ctx, `
		UPDATE projects SET `+strings.Join(set, ", ")+`
		WHERE id = $1::uuid AND deleted_at IS NULL
		RETURNING `+projectColumns,
		args...,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.Project{}, projects.ErrProjectNotFound
		}
		return projects.Project{}, fmt.Errorf("updating project: %w", err)
	}
	return out, nil
}

// ConfirmLocation is a narrow update — only latitude/longitude plus the
// freshness/attribution pair — deliberately separate from UpdateProject's
// full-record-replace shape, so confirming a location can never silently
// clobber a project's other fields.
func (r *Repository) ConfirmLocation(ctx context.Context, projectID string, latitude, longitude float64, recordedBy string) (projects.Project, error) {
	out, err := scanProject(r.pool.QueryRow(ctx, `
		UPDATE projects SET
			latitude = $2, longitude = $3, location_recorded_at = now(), location_recorded_by = $4::uuid
		WHERE id = $1::uuid AND deleted_at IS NULL
		RETURNING `+projectColumns,
		projectID, latitude, longitude, recordedBy,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.Project{}, projects.ErrProjectNotFound
		}
		return projects.Project{}, fmt.Errorf("confirming location: %w", err)
	}
	return out, nil
}

func (r *Repository) SoftDeleteProject(ctx context.Context, projectID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE projects SET deleted_at = now() WHERE id = $1::uuid AND deleted_at IS NULL`, projectID)
	if err != nil {
		return fmt.Errorf("deleting project: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projects.ErrProjectNotFound
	}
	return nil
}

func (r *Repository) ListProjectsByOrganization(ctx context.Context, organizationID string) ([]projects.Project, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+projectColumns+` FROM projects
		WHERE organization_id = $1::uuid AND deleted_at IS NULL
		ORDER BY created_at
	`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	defer rows.Close()

	var out []projects.Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning project: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repository) AddProgressSnapshot(ctx context.Context, s projects.ProgressSnapshot) (projects.ProgressSnapshot, error) {
	var out projects.ProgressSnapshot
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_progress_snapshots (project_id, recorded_on, percent)
		VALUES ($1::uuid, $2, $3)
		ON CONFLICT (project_id, recorded_on) DO UPDATE SET percent = EXCLUDED.percent
		RETURNING id::text, project_id::text, recorded_on, percent
	`, s.ProjectID, s.RecordedOn, s.Percent).Scan(&out.ID, &out.ProjectID, &out.RecordedOn, &out.Percent)
	if err != nil {
		return projects.ProgressSnapshot{}, fmt.Errorf("recording progress snapshot: %w", err)
	}
	return out, nil
}

func (r *Repository) ListProgressSnapshots(ctx context.Context, projectID string) ([]projects.ProgressSnapshot, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, project_id::text, recorded_on, percent
		FROM project_progress_snapshots WHERE project_id = $1::uuid
		ORDER BY recorded_on
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing progress snapshots: %w", err)
	}
	defer rows.Close()

	var out []projects.ProgressSnapshot
	for rows.Next() {
		var s projects.ProgressSnapshot
		if err := rows.Scan(&s.ID, &s.ProjectID, &s.RecordedOn, &s.Percent); err != nil {
			return nil, fmt.Errorf("scanning progress snapshot: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const orgLinkColumns = `
	id::text, project_id::text, organization_id::text, organization_type,
	ceiling_role_id::text, assigned_by::text, is_active, created_at
`

func (r *Repository) LinkOrganization(ctx context.Context, link projects.OrganizationLink) (projects.OrganizationLink, error) {
	organizationType := link.OrganizationType
	if organizationType == "" {
		organizationType = "collaborator"
	}

	var out projects.OrganizationLink
	err := r.pool.QueryRow(ctx, `
		INSERT INTO project_organizations (project_id, organization_id, organization_type, ceiling_role_id, assigned_by)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5::uuid)
		RETURNING `+orgLinkColumns,
		link.ProjectID, link.OrganizationID, organizationType, link.CeilingRoleID, link.AssignedBy,
	).Scan(&out.ID, &out.ProjectID, &out.OrganizationID, &out.OrganizationType, &out.CeilingRoleID, &out.AssignedBy, &out.IsActive, &out.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return projects.OrganizationLink{}, projects.ErrAlreadyLinked
		}
		if isTriggerRejection(err) {
			return projects.OrganizationLink{}, projects.ErrInvalidRoleOrScope
		}
		return projects.OrganizationLink{}, fmt.Errorf("linking organization: %w", err)
	}
	return out, nil
}

func (r *Repository) FindOrganizationLink(ctx context.Context, projectID, organizationID string) (projects.OrganizationLink, error) {
	var out projects.OrganizationLink
	err := r.pool.QueryRow(ctx, `
		SELECT `+orgLinkColumns+` FROM project_organizations
		WHERE project_id = $1::uuid AND organization_id = $2::uuid AND is_active
	`, projectID, organizationID).Scan(&out.ID, &out.ProjectID, &out.OrganizationID, &out.OrganizationType, &out.CeilingRoleID, &out.AssignedBy, &out.IsActive, &out.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.OrganizationLink{}, projects.ErrOrganizationLinkNotFound
		}
		return projects.OrganizationLink{}, fmt.Errorf("finding organization link: %w", err)
	}
	return out, nil
}

func (r *Repository) FindOrganizationLinkByID(ctx context.Context, linkID string) (projects.OrganizationLink, error) {
	var out projects.OrganizationLink
	err := r.pool.QueryRow(ctx, `
		SELECT `+orgLinkColumns+` FROM project_organizations WHERE id = $1::uuid
	`, linkID).Scan(&out.ID, &out.ProjectID, &out.OrganizationID, &out.OrganizationType, &out.CeilingRoleID, &out.AssignedBy, &out.IsActive, &out.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.OrganizationLink{}, projects.ErrOrganizationLinkNotFound
		}
		return projects.OrganizationLink{}, fmt.Errorf("finding organization link: %w", err)
	}
	return out, nil
}

func (r *Repository) ListOrganizationLinks(ctx context.Context, projectID string) ([]projects.OrganizationLink, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+orgLinkColumns+` FROM project_organizations
		WHERE project_id = $1::uuid
		ORDER BY created_at
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing organization links: %w", err)
	}
	defer rows.Close()

	var out []projects.OrganizationLink
	for rows.Next() {
		var link projects.OrganizationLink
		if err := rows.Scan(&link.ID, &link.ProjectID, &link.OrganizationID, &link.OrganizationType, &link.CeilingRoleID, &link.AssignedBy, &link.IsActive, &link.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning organization link: %w", err)
		}
		out = append(out, link)
	}
	return out, rows.Err()
}

func (r *Repository) DeactivateOrganizationLink(ctx context.Context, linkID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE project_organizations SET is_active = false WHERE id = $1::uuid`, linkID)
	if err != nil {
		return fmt.Errorf("deactivating organization link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projects.ErrOrganizationLinkNotFound
	}
	return nil
}

const membershipColumns = `
	pm.id::text, pm.project_id::text, pm.user_id::text, u.email, u.display_name,
	pm.organization_id::text, coalesce(pm.project_organization_id::text, ''),
	pm.role_id::text, ro.name, pm.is_active, pm.created_at
`

// AddMembership upserts rather than plain-inserts: project_memberships has
// a UNIQUE(project_id, user_id) with no partial-active exception, so a
// previously-removed member (is_active = false) would otherwise permanently
// collide with that constraint and could never be re-added. Reactivating a
// still-active row is refused the same way a fresh duplicate would be: the
// UPDATE's WHERE clause only matches an inactive row, so an active one
// leaves RETURNING empty (pgx.ErrNoRows) rather than silently re-granting
// access.
func (r *Repository) AddMembership(ctx context.Context, m projects.Membership) (projects.Membership, error) {
	var out projects.Membership
	err := r.pool.QueryRow(ctx, `
		WITH upserted AS (
			INSERT INTO project_memberships (project_id, user_id, organization_id, project_organization_id, role_id)
			VALUES ($1::uuid, $2::uuid, $3::uuid, nullif($4, '')::uuid, $5::uuid)
			ON CONFLICT (project_id, user_id) DO UPDATE SET
				organization_id = EXCLUDED.organization_id,
				project_organization_id = EXCLUDED.project_organization_id,
				role_id = EXCLUDED.role_id,
				is_active = true,
				disabled_by = NULL
			WHERE project_memberships.is_active = false
			RETURNING *
		)
		SELECT `+membershipColumns+`
		FROM upserted pm
		JOIN users u ON u.id = pm.user_id
		JOIN roles ro ON ro.id = pm.role_id
	`, m.ProjectID, m.UserID, m.OrganizationID, m.OrganizationLinkID, m.RoleID).Scan(
		&out.ID, &out.ProjectID, &out.UserID, &out.UserEmail, &out.UserName,
		&out.OrganizationID, &out.OrganizationLinkID, &out.RoleID, &out.RoleName, &out.IsActive, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.Membership{}, projects.ErrAlreadyMember
		}
		if isTriggerRejection(err) {
			return projects.Membership{}, projects.ErrInvalidRoleOrScope
		}
		return projects.Membership{}, fmt.Errorf("adding membership: %w", err)
	}
	return out, nil
}

func (r *Repository) FindMembership(ctx context.Context, projectID, userID string) (projects.Membership, error) {
	var out projects.Membership
	err := r.pool.QueryRow(ctx, `
		SELECT `+membershipColumns+`
		FROM project_memberships pm
		JOIN users u ON u.id = pm.user_id
		JOIN roles ro ON ro.id = pm.role_id
		WHERE pm.project_id = $1::uuid AND pm.user_id = $2::uuid AND pm.is_active
	`, projectID, userID).Scan(
		&out.ID, &out.ProjectID, &out.UserID, &out.UserEmail, &out.UserName,
		&out.OrganizationID, &out.OrganizationLinkID, &out.RoleID, &out.RoleName, &out.IsActive, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.Membership{}, projects.ErrNotAMember
		}
		return projects.Membership{}, fmt.Errorf("finding membership: %w", err)
	}
	return out, nil
}

func (r *Repository) ListMemberProjectIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT project_id::text FROM project_memberships WHERE user_id = $1::uuid AND is_active`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing member project ids: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning project id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *Repository) ListMemberships(ctx context.Context, projectID string) ([]projects.Membership, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+membershipColumns+`
		FROM project_memberships pm
		JOIN users u ON u.id = pm.user_id
		JOIN roles ro ON ro.id = pm.role_id
		WHERE pm.project_id = $1::uuid AND pm.is_active
		ORDER BY pm.created_at
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing memberships: %w", err)
	}
	defer rows.Close()

	var out []projects.Membership
	for rows.Next() {
		var m projects.Membership
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.UserID, &m.UserEmail, &m.UserName,
			&m.OrganizationID, &m.OrganizationLinkID, &m.RoleID, &m.RoleName, &m.IsActive, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning membership: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repository) UpdateMembershipRole(ctx context.Context, projectID, userID, roleID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE project_memberships SET role_id = $3::uuid
		WHERE project_id = $1::uuid AND user_id = $2::uuid
	`, projectID, userID, roleID)
	if err != nil {
		if isTriggerRejection(err) {
			return projects.ErrInvalidRoleOrScope
		}
		return fmt.Errorf("updating membership role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projects.ErrMembershipNotFound
	}
	return nil
}

func (r *Repository) DeactivateMembership(ctx context.Context, projectID, userID, disabledBy string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE project_memberships SET is_active = false, disabled_by = $3::uuid
		WHERE project_id = $1::uuid AND user_id = $2::uuid
	`, projectID, userID, disabledBy)
	if err != nil {
		return fmt.Errorf("deactivating membership: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projects.ErrMembershipNotFound
	}
	return nil
}

const categoryColumns = `id::text, label, sort_order, created_at`

func scanCategory(row pgx.Row) (projects.ProjectCategory, error) {
	var c projects.ProjectCategory
	err := row.Scan(&c.ID, &c.Label, &c.SortOrder, &c.CreatedAt)
	return c, err
}

func (r *Repository) ListProjectCategories(ctx context.Context) ([]projects.ProjectCategory, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+categoryColumns+` FROM project_categories ORDER BY sort_order`)
	if err != nil {
		return nil, fmt.Errorf("listing project categories: %w", err)
	}
	defer rows.Close()

	var list []projects.ProjectCategory
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning project category: %w", err)
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

func (r *Repository) CreateProjectCategory(ctx context.Context, c projects.ProjectCategory) (projects.ProjectCategory, error) {
	created, err := scanCategory(r.pool.QueryRow(ctx, `
		INSERT INTO project_categories (label, sort_order) VALUES ($1, $2)
		RETURNING `+categoryColumns,
		c.Label, c.SortOrder,
	))
	if err != nil {
		return projects.ProjectCategory{}, fmt.Errorf("creating project category: %w", err)
	}
	return created, nil
}

func (r *Repository) FindProjectCategoryByID(ctx context.Context, categoryID string) (projects.ProjectCategory, error) {
	c, err := scanCategory(r.pool.QueryRow(ctx, `SELECT `+categoryColumns+` FROM project_categories WHERE id = $1::uuid`, categoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return projects.ProjectCategory{}, projects.ErrCategoryNotFound
	}
	if err != nil {
		return projects.ProjectCategory{}, fmt.Errorf("finding project category: %w", err)
	}
	return c, nil
}

func (r *Repository) DeleteProjectCategory(ctx context.Context, categoryID string) error {
	var inUse bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE category_id = $1::uuid AND deleted_at IS NULL)`, categoryID).Scan(&inUse); err != nil {
		return fmt.Errorf("checking project category usage: %w", err)
	}
	if inUse {
		return projects.ErrCategoryInUse
	}

	tag, err := r.pool.Exec(ctx, `DELETE FROM project_categories WHERE id = $1::uuid`, categoryID)
	if err != nil {
		return fmt.Errorf("deleting project category: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projects.ErrCategoryNotFound
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// isTriggerRejection matches a plain RAISE EXCEPTION from
// enforce_role_scope/enforce_ceiling_role_scope/enforce_project_membership_ceiling
// (ADR-0025), which plpgsql raises with the default SQLSTATE P0001.
func isTriggerRejection(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "P0001"
}
