// Package postgres is the Postgres adapter for the checklists module
// (ADR-0016): it implements checklists.Repository against the
// checklist_templates, checklist_template_items, checklists, and
// checklist_items tables, and contains no business logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/checklists"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const templateColumns = `
	id::text, organization_id::text, root_uuid::text, parent_id::text, version, is_current,
	name, coalesce(norm, ''), is_master, is_premium, price_cents,
	coalesce(stripe_price_id, ''), coalesce(stripe_product_id, ''), coalesce(commercial_description, ''),
	valid_from, valid_until, is_archived, created_by::text, created_at
`

func scanTemplate(row pgx.Row) (checklists.ChecklistTemplate, error) {
	var t checklists.ChecklistTemplate
	var organizationID, parentID *string
	err := row.Scan(&t.ID, &organizationID, &t.RootUUID, &parentID, &t.Version, &t.IsCurrent,
		&t.Name, &t.Norm, &t.IsMaster, &t.IsPremium, &t.PriceCents,
		&t.StripePriceID, &t.StripeProductID, &t.CommercialDescription,
		&t.ValidFrom, &t.ValidUntil, &t.IsArchived, &t.CreatedBy, &t.CreatedAt)
	t.OrganizationID, t.ParentID = organizationID, parentID
	return t, err
}

func scanTemplateItem(row pgx.Row) (checklists.ChecklistTemplateItem, error) {
	var i checklists.ChecklistTemplateItem
	err := row.Scan(&i.ID, &i.ChecklistTemplateID, &i.Position, &i.Concept)
	return i, err
}

func (r *Repository) CreateTemplate(ctx context.Context, t checklists.ChecklistTemplate, items []checklists.ChecklistTemplateItem) (checklists.ChecklistTemplate, []checklists.ChecklistTemplateItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	created, err := insertTemplate(ctx, tx, t)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, err
	}
	createdItems, err := insertTemplateItems(ctx, tx, created.ID, items)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return checklists.ChecklistTemplate{}, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, createdItems, nil
}

func insertTemplate(ctx context.Context, tx pgx.Tx, t checklists.ChecklistTemplate) (checklists.ChecklistTemplate, error) {
	row := tx.QueryRow(ctx, `
		INSERT INTO checklist_templates (id, organization_id, root_uuid, parent_id, version, is_current,
			name, norm, is_master, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9, $10)
		RETURNING `+templateColumns,
		t.ID, t.OrganizationID, t.RootUUID, t.ParentID, t.Version, t.IsCurrent,
		t.Name, t.Norm, t.IsMaster, t.CreatedBy)
	created, err := scanTemplate(row)
	if err != nil {
		return checklists.ChecklistTemplate{}, fmt.Errorf("creating template: %w", err)
	}
	return created, nil
}

func insertTemplateItems(ctx context.Context, tx pgx.Tx, templateID string, items []checklists.ChecklistTemplateItem) ([]checklists.ChecklistTemplateItem, error) {
	created := make([]checklists.ChecklistTemplateItem, 0, len(items))
	for _, item := range items {
		row := tx.QueryRow(ctx, `
			INSERT INTO checklist_template_items (checklist_template_id, position, concept)
			VALUES ($1, $2, $3)
			RETURNING id::text, checklist_template_id::text, position, concept`,
			templateID, item.Position, item.Concept)
		ci, err := scanTemplateItem(row)
		if err != nil {
			return nil, fmt.Errorf("creating template item: %w", err)
		}
		created = append(created, ci)
	}
	return created, nil
}

func (r *Repository) FindTemplateByID(ctx context.Context, templateID string) (checklists.ChecklistTemplate, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+templateColumns+` FROM checklist_templates WHERE id = $1`, templateID)
	t, err := scanTemplate(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return checklists.ChecklistTemplate{}, checklists.ErrTemplateNotFound
	}
	if err != nil {
		return checklists.ChecklistTemplate{}, fmt.Errorf("finding template: %w", err)
	}
	return t, nil
}

func (r *Repository) ListTemplateItems(ctx context.Context, templateID string) ([]checklists.ChecklistTemplateItem, error) {
	rows, err := r.pool.Query(ctx, `SELECT id::text, checklist_template_id::text, position, concept FROM checklist_template_items WHERE checklist_template_id = $1 ORDER BY position`, templateID)
	if err != nil {
		return nil, fmt.Errorf("listing template items: %w", err)
	}
	defer rows.Close()

	var list []checklists.ChecklistTemplateItem
	for rows.Next() {
		i, err := scanTemplateItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning template item: %w", err)
		}
		list = append(list, i)
	}
	return list, rows.Err()
}

func (r *Repository) ListVisibleTemplates(ctx context.Context, organizationID string) ([]checklists.ChecklistTemplate, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+templateColumns+` FROM checklist_templates
		WHERE is_current AND NOT is_archived AND (organization_id = $1 OR is_master)
		ORDER BY is_master, name`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing templates: %w", err)
	}
	defer rows.Close()

	var list []checklists.ChecklistTemplate
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning template: %w", err)
		}
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts, err := r.countTemplateItems(ctx, templateIDs(list))
	if err != nil {
		return nil, fmt.Errorf("counting template items: %w", err)
	}
	for i := range list {
		list[i].ItemCount = counts[list[i].ID]
	}
	return list, nil
}

func templateIDs(templates []checklists.ChecklistTemplate) []string {
	ids := make([]string, len(templates))
	for i, t := range templates {
		ids[i] = t.ID
	}
	return ids
}

// countTemplateItems returns how many items each of the given templates
// has, in one query — ListVisibleTemplates's caller wants a count per
// template, not the N+1 queries looping ListTemplateItems would cost.
func (r *Repository) countTemplateItems(ctx context.Context, templateIDs []string) (map[string]int, error) {
	counts := make(map[string]int, len(templateIDs))
	if len(templateIDs) == 0 {
		return counts, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT checklist_template_id::text, count(*)
		FROM checklist_template_items
		WHERE checklist_template_id::text = ANY($1)
		GROUP BY checklist_template_id`, templateIDs)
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

func (r *Repository) CreateTemplateVersion(ctx context.Context, previous, next checklists.ChecklistTemplate, items []checklists.ChecklistTemplateItem) (checklists.ChecklistTemplate, []checklists.ChecklistTemplateItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// idx_checklist_templates_current is a unique index on root_uuid
	// WHERE is_current: the previous version has to stop being current
	// before the next one can start, even within this one transaction,
	// or the two rows briefly collide on that index.
	if _, err := tx.Exec(ctx, `UPDATE checklist_templates SET is_current = false WHERE id = $1`, previous.ID); err != nil {
		return checklists.ChecklistTemplate{}, nil, fmt.Errorf("superseding previous template version: %w", err)
	}
	created, err := insertTemplate(ctx, tx, next)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, err
	}
	createdItems, err := insertTemplateItems(ctx, tx, created.ID, items)
	if err != nil {
		return checklists.ChecklistTemplate{}, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return checklists.ChecklistTemplate{}, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, createdItems, nil
}

func (r *Repository) ArchiveTemplate(ctx context.Context, templateID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE checklist_templates SET is_archived = true WHERE id = $1`, templateID)
	if err != nil {
		return fmt.Errorf("archiving template: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return checklists.ErrTemplateNotFound
	}
	return nil
}

func (r *Repository) SetTemplatePricing(ctx context.Context, templateID string, priceCents int, stripePriceID, stripeProductID, commercialDescription string) (checklists.ChecklistTemplate, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE checklist_templates SET
			is_premium = true, price_cents = $2,
			stripe_price_id = nullif($3, ''), stripe_product_id = nullif($4, ''),
			commercial_description = nullif($5, '')
		WHERE id = $1
		RETURNING `+templateColumns+`
	`, templateID, priceCents, stripePriceID, stripeProductID, commercialDescription)
	t, err := scanTemplate(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return checklists.ChecklistTemplate{}, checklists.ErrTemplateNotFound
	}
	if err != nil {
		return checklists.ChecklistTemplate{}, fmt.Errorf("setting template pricing: %w", err)
	}
	return t, nil
}

const checklistColumns = `
	id::text, project_id::text, checklist_template_id::text, root_uuid::text, parent_id::text,
	version, is_current, coalesce(location, ''), is_finished, is_archived, created_by::text, created_at
`

func scanChecklist(row pgx.Row) (checklists.Checklist, error) {
	var c checklists.Checklist
	var parentID *string
	err := row.Scan(&c.ID, &c.ProjectID, &c.ChecklistTemplateID, &c.RootUUID, &parentID,
		&c.Version, &c.IsCurrent, &c.Location, &c.IsFinished, &c.IsArchived, &c.CreatedBy, &c.CreatedAt)
	c.ParentID = parentID
	return c, err
}

func scanChecklistItem(row pgx.Row) (checklists.ChecklistItem, error) {
	var i checklists.ChecklistItem
	var templateItemID *string
	err := row.Scan(&i.ID, &i.ChecklistID, &templateItemID, &i.Concept, &i.Passes, &i.Comment)
	i.ChecklistTemplateItemID = templateItemID
	return i, err
}

func insertChecklist(ctx context.Context, tx pgx.Tx, c checklists.Checklist) (checklists.Checklist, error) {
	row := tx.QueryRow(ctx, `
		INSERT INTO checklists (id, project_id, checklist_template_id, root_uuid, parent_id, version, is_current,
			location, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9)
		RETURNING `+checklistColumns,
		c.ID, c.ProjectID, c.ChecklistTemplateID, c.RootUUID, c.ParentID, c.Version, c.IsCurrent,
		c.Location, c.CreatedBy)
	created, err := scanChecklist(row)
	if err != nil {
		return checklists.Checklist{}, fmt.Errorf("creating checklist: %w", err)
	}
	return created, nil
}

// copyTemplateItemsIntoChecklist snapshots templateID's current items
// into fresh, unfilled checklist_items rows — the copy that keeps a
// filled checklist stable even if the template is edited afterward
// (ADR-0011, ADR-0027).
func copyTemplateItemsIntoChecklist(ctx context.Context, tx pgx.Tx, checklistID, templateID string) ([]checklists.ChecklistItem, error) {
	rows, err := tx.Query(ctx, `
		WITH inserted AS (
			INSERT INTO checklist_items (checklist_id, checklist_template_item_id, concept)
			SELECT $1, id, concept FROM checklist_template_items WHERE checklist_template_id = $2 ORDER BY position
			RETURNING id, checklist_id, checklist_template_item_id, concept, passes, comment
		)
		SELECT id::text, checklist_id::text, checklist_template_item_id::text, concept, passes, coalesce(comment, '')
		FROM inserted`,
		checklistID, templateID)
	if err != nil {
		return nil, fmt.Errorf("copying template items into checklist: %w", err)
	}
	defer rows.Close()

	var items []checklists.ChecklistItem
	for rows.Next() {
		i, err := scanChecklistItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning checklist item: %w", err)
		}
		items = append(items, i)
	}
	return items, rows.Err()
}

func (r *Repository) CreateChecklist(ctx context.Context, c checklists.Checklist) (checklists.Checklist, []checklists.ChecklistItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return checklists.Checklist{}, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	created, err := insertChecklist(ctx, tx, c)
	if err != nil {
		return checklists.Checklist{}, nil, err
	}
	items, err := copyTemplateItemsIntoChecklist(ctx, tx, created.ID, created.ChecklistTemplateID)
	if err != nil {
		return checklists.Checklist{}, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return checklists.Checklist{}, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, items, nil
}

func (r *Repository) FindChecklistByID(ctx context.Context, checklistID string) (checklists.Checklist, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+checklistColumns+` FROM checklists WHERE id = $1`, checklistID)
	c, err := scanChecklist(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return checklists.Checklist{}, checklists.ErrChecklistNotFound
	}
	if err != nil {
		return checklists.Checklist{}, fmt.Errorf("finding checklist: %w", err)
	}
	return c, nil
}

func (r *Repository) ListChecklistItems(ctx context.Context, checklistID string) ([]checklists.ChecklistItem, error) {
	rows, err := r.pool.Query(ctx, `SELECT id::text, checklist_id::text, checklist_template_item_id::text, concept, passes, coalesce(comment, '') FROM checklist_items WHERE checklist_id = $1`, checklistID)
	if err != nil {
		return nil, fmt.Errorf("listing checklist items: %w", err)
	}
	defer rows.Close()

	var list []checklists.ChecklistItem
	for rows.Next() {
		i, err := scanChecklistItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning checklist item: %w", err)
		}
		list = append(list, i)
	}
	return list, rows.Err()
}

func (r *Repository) ListChecklistsByProject(ctx context.Context, projectID string) ([]checklists.Checklist, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+checklistColumns+` FROM checklists WHERE project_id = $1 AND is_current ORDER BY created_at`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing checklists: %w", err)
	}
	defer rows.Close()

	var list []checklists.Checklist
	for rows.Next() {
		c, err := scanChecklist(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning checklist: %w", err)
		}
		list = append(list, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	counts, err := r.countChecklistItems(ctx, checklistIDs(list))
	if err != nil {
		return nil, fmt.Errorf("counting checklist items: %w", err)
	}
	for i := range list {
		c := counts[list[i].ID]
		list[i].ItemCount, list[i].CheckedCount, list[i].PassedCount = c.total, c.checked, c.passed
	}
	return list, nil
}

func checklistIDs(list []checklists.Checklist) []string {
	ids := make([]string, len(list))
	for i, c := range list {
		ids[i] = c.ID
	}
	return ids
}

type itemCounts struct {
	total   int
	checked int
	passed  int
}

// countChecklistItems returns each checklist's total item count,
// how many of those are checked (Passes filled in, pass or fail — progress),
// and how many passed (compliance), in one query — ListChecklistsByProject's
// caller wants both per-checklist, not the N+1 queries looping
// ListChecklistItems would cost. Keeping checked and passed separate
// matters: a finished checklist can have every item checked but not every
// item passed, and collapsing those into one count would hide that.
func (r *Repository) countChecklistItems(ctx context.Context, checklistIDs []string) (map[string]itemCounts, error) {
	counts := make(map[string]itemCounts, len(checklistIDs))
	if len(checklistIDs) == 0 {
		return counts, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT checklist_id::text, count(*), count(passes), count(*) FILTER (WHERE passes)
		FROM checklist_items
		WHERE checklist_id::text = ANY($1)
		GROUP BY checklist_id`, checklistIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		var c itemCounts
		if err := rows.Scan(&id, &c.total, &c.checked, &c.passed); err != nil {
			return nil, err
		}
		counts[id] = c
	}
	return counts, rows.Err()
}

func (r *Repository) UpdateChecklistItem(ctx context.Context, itemID string, passes *bool, comment string) (checklists.ChecklistItem, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE checklist_items SET passes = $2, comment = NULLIF($3, '')
		WHERE id = $1
		RETURNING id::text, checklist_id::text, checklist_template_item_id::text, concept, passes, coalesce(comment, '')`,
		itemID, passes, comment)
	updated, err := scanChecklistItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return checklists.ChecklistItem{}, checklists.ErrChecklistNotFound
	}
	if err != nil {
		return checklists.ChecklistItem{}, fmt.Errorf("updating checklist item: %w", err)
	}
	return updated, nil
}

func (r *Repository) FinishChecklist(ctx context.Context, checklistID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE checklists SET is_finished = true WHERE id = $1`, checklistID)
	if err != nil {
		return fmt.Errorf("finishing checklist: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return checklists.ErrChecklistNotFound
	}
	return nil
}

func (r *Repository) CreateChecklistVersion(ctx context.Context, previous, next checklists.Checklist) (checklists.Checklist, []checklists.ChecklistItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return checklists.Checklist{}, nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// idx_checklists_current is a unique index on root_uuid WHERE
	// is_current: the previous version has to stop being current before
	// the next one can start, even within this one transaction, or the
	// two rows briefly collide on that index.
	if _, err := tx.Exec(ctx, `UPDATE checklists SET is_current = false WHERE id = $1`, previous.ID); err != nil {
		return checklists.Checklist{}, nil, fmt.Errorf("superseding previous checklist version: %w", err)
	}
	created, err := insertChecklist(ctx, tx, next)
	if err != nil {
		return checklists.Checklist{}, nil, err
	}
	items, err := copyTemplateItemsIntoChecklist(ctx, tx, created.ID, created.ChecklistTemplateID)
	if err != nil {
		return checklists.Checklist{}, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return checklists.Checklist{}, nil, fmt.Errorf("committing transaction: %w", err)
	}
	return created, items, nil
}
