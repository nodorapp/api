// Package postgres is the Postgres adapter for the observations module
// (ADR-0016): it implements observations.Repository against the
// observations, media_assets, and documents tables, and contains no
// business logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/observations"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// maxSequenceRetries bounds the retry loop for the sequence_number race
// described on CreateObservation: a few attempts under real concurrency
// (one project rarely has many simultaneous observation creators) is
// enough without a dedicated per-project counter table the schema
// doesn't have.
const maxSequenceRetries = 5

const observationColumns = `
	id::text, project_id::text, sequence_number, kind, coalesce(comment, ''),
	classification_id::text, latitude, longitude, status, is_hidden, created_from,
	created_by::text, created_at, updated_at
`

func scanObservation(row pgx.Row) (observations.Observation, error) {
	var o observations.Observation
	err := row.Scan(&o.ID, &o.ProjectID, &o.SequenceNumber, &o.Kind, &o.Comment,
		&o.ClassificationID, &o.Latitude, &o.Longitude, &o.Status, &o.IsHidden, &o.CreatedFrom,
		&o.CreatedBy, &o.CreatedAt, &o.UpdatedAt)
	return o, err
}

// CreateObservation computes the next sequence_number for the project in
// the same INSERT (observations.sequence_number has no DEFAULT; the
// application assigns it) and retries on a unique_violation, since two
// concurrent inserts for the same project can race to the same number.
func (r *Repository) CreateObservation(ctx context.Context, o observations.Observation) (observations.Observation, error) {
	const query = `
		INSERT INTO observations (project_id, sequence_number, kind, comment, classification_id, latitude, longitude, status, created_from, created_by)
		VALUES ($1, (SELECT coalesce(max(sequence_number), 0) + 1 FROM observations WHERE project_id = $1),
			$2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING ` + observationColumns

	var lastErr error
	for attempt := 0; attempt < maxSequenceRetries; attempt++ {
		row := r.pool.QueryRow(ctx, query, o.ProjectID, o.Kind, o.Comment, o.ClassificationID,
			o.Latitude, o.Longitude, o.Status, o.CreatedFrom, o.CreatedBy)
		created, err := scanObservation(row)
		if err == nil {
			return created, nil
		}
		if !isUniqueViolation(err) {
			return observations.Observation{}, fmt.Errorf("creating observation: %w", err)
		}
		lastErr = err
	}
	return observations.Observation{}, fmt.Errorf("creating observation after %d attempts: %w", maxSequenceRetries, lastErr)
}

func (r *Repository) FindObservationByID(ctx context.Context, observationID string) (observations.Observation, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+observationColumns+` FROM observations WHERE id = $1`, observationID)
	o, err := scanObservation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return observations.Observation{}, observations.ErrObservationNotFound
	}
	if err != nil {
		return observations.Observation{}, fmt.Errorf("finding observation: %w", err)
	}
	return o, nil
}

func (r *Repository) ListObservationsByProject(ctx context.Context, projectID string) ([]observations.Observation, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+observationColumns+` FROM observations WHERE project_id = $1 ORDER BY sequence_number`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing observations: %w", err)
	}
	defer rows.Close()

	var list []observations.Observation
	for rows.Next() {
		o, err := scanObservation(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning observation: %w", err)
		}
		list = append(list, o)
	}
	return list, rows.Err()
}

func (r *Repository) UpdateObservation(ctx context.Context, observationID string, o observations.Observation) (observations.Observation, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE observations SET comment = $2, classification_id = $3, latitude = $4, longitude = $5,
			status = $6, updated_at = now()
		WHERE id = $1
		RETURNING `+observationColumns,
		observationID, o.Comment, o.ClassificationID, o.Latitude, o.Longitude, o.Status)
	updated, err := scanObservation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return observations.Observation{}, observations.ErrObservationNotFound
	}
	if err != nil {
		return observations.Observation{}, fmt.Errorf("updating observation: %w", err)
	}
	return updated, nil
}

func (r *Repository) HideObservation(ctx context.Context, observationID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE observations SET is_hidden = true, updated_at = now() WHERE id = $1`, observationID)
	if err != nil {
		return fmt.Errorf("hiding observation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return observations.ErrObservationNotFound
	}
	return nil
}

const mediaAssetColumns = `
	id::text, owner_type, owner_id::text, storage_key, mime_type, size_bytes,
	coalesce(checksum, ''), latitude, longitude, coalesce(comment, ''), sequence_number,
	status, uploaded_from, created_by::text, created_at
`

func scanMediaAsset(row pgx.Row) (observations.MediaAsset, error) {
	var m observations.MediaAsset
	err := row.Scan(&m.ID, &m.OwnerType, &m.OwnerID, &m.StorageKey, &m.MimeType, &m.SizeBytes,
		&m.Checksum, &m.Latitude, &m.Longitude, &m.Comment, &m.SequenceNumber,
		&m.Status, &m.UploadedFrom, &m.CreatedBy, &m.CreatedAt)
	return m, err
}

func (r *Repository) CreateMediaAsset(ctx context.Context, m observations.MediaAsset) (observations.MediaAsset, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO media_assets (owner_type, owner_id, storage_key, mime_type, size_bytes, checksum,
			latitude, longitude, comment, sequence_number, status, uploaded_from, created_by)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+mediaAssetColumns,
		m.OwnerType, m.OwnerID, m.StorageKey, m.MimeType, m.SizeBytes, m.Checksum,
		m.Latitude, m.Longitude, m.Comment, m.SequenceNumber, m.Status, m.UploadedFrom, m.CreatedBy)
	created, err := scanMediaAsset(row)
	if err != nil {
		return observations.MediaAsset{}, fmt.Errorf("creating media asset: %w", err)
	}
	return created, nil
}

func (r *Repository) FindMediaAssetByID(ctx context.Context, mediaAssetID string) (observations.MediaAsset, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+mediaAssetColumns+` FROM media_assets WHERE id = $1`, mediaAssetID)
	m, err := scanMediaAsset(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return observations.MediaAsset{}, observations.ErrMediaAssetNotFound
	}
	if err != nil {
		return observations.MediaAsset{}, fmt.Errorf("finding media asset: %w", err)
	}
	return m, nil
}

func (r *Repository) ListMediaAssetsByOwner(ctx context.Context, ownerType, ownerID string) ([]observations.MediaAsset, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+mediaAssetColumns+` FROM media_assets WHERE owner_type = $1 AND owner_id = $2 ORDER BY created_at`, ownerType, ownerID)
	if err != nil {
		return nil, fmt.Errorf("listing media assets: %w", err)
	}
	defer rows.Close()

	var list []observations.MediaAsset
	for rows.Next() {
		m, err := scanMediaAsset(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning media asset: %w", err)
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *Repository) MarkMediaAssetAvailable(ctx context.Context, mediaAssetID string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE media_assets SET status = 'available' WHERE id = $1`, mediaAssetID)
	if err != nil {
		return fmt.Errorf("marking media asset available: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return observations.ErrMediaAssetNotFound
	}
	return nil
}

const documentColumns = `
	id::text, project_id::text, title, category, media_asset_id::text, created_by::text, created_at
`

func scanDocument(row pgx.Row) (observations.Document, error) {
	var d observations.Document
	err := row.Scan(&d.ID, &d.ProjectID, &d.Title, &d.Category, &d.MediaAssetID, &d.CreatedBy, &d.CreatedAt)
	return d, err
}

// CreateDocumentWithMedia inserts the media asset first (pending) and
// then the document referencing it, in one transaction: documents.media_asset_id
// is NOT NULL, so the media row has to exist before the document can.
// d.ID is the caller's pre-generated UUID (see observations.Service.CreateDocument);
// m.OwnerID is set to that same id, naming the document as its owner
// even though the document row doesn't exist until this call returns.
func (r *Repository) CreateDocumentWithMedia(ctx context.Context, d observations.Document, m observations.MediaAsset) (observations.Document, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return observations.Document{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var mediaAssetID string
	err = tx.QueryRow(ctx, `
		INSERT INTO media_assets (owner_type, owner_id, storage_key, mime_type, size_bytes, status, uploaded_from, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id::text`,
		m.OwnerType, m.OwnerID, m.StorageKey, m.MimeType, m.SizeBytes, m.Status, m.UploadedFrom, m.CreatedBy,
	).Scan(&mediaAssetID)
	if err != nil {
		return observations.Document{}, fmt.Errorf("creating document's media asset: %w", err)
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO documents (id, project_id, title, category, media_asset_id, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+documentColumns,
		d.ID, d.ProjectID, d.Title, d.Category, mediaAssetID, d.CreatedBy)
	created, err := scanDocument(row)
	if err != nil {
		return observations.Document{}, fmt.Errorf("creating document: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return observations.Document{}, fmt.Errorf("committing transaction: %w", err)
	}
	return created, nil
}

func (r *Repository) FindDocumentByID(ctx context.Context, documentID string) (observations.Document, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+documentColumns+` FROM documents WHERE id = $1`, documentID)
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return observations.Document{}, observations.ErrDocumentNotFound
	}
	if err != nil {
		return observations.Document{}, fmt.Errorf("finding document: %w", err)
	}
	return d, nil
}

func (r *Repository) ListDocumentsByProject(ctx context.Context, projectID string) ([]observations.Document, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+documentColumns+` FROM documents WHERE project_id = $1 ORDER BY created_at`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing documents: %w", err)
	}
	defer rows.Close()

	var list []observations.Document
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning document: %w", err)
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

const classificationColumns = `id::text, organization_id::text, label, sort_order, created_at`

func scanClassification(row pgx.Row) (observations.ObservationClassification, error) {
	var c observations.ObservationClassification
	err := row.Scan(&c.ID, &c.OrganizationID, &c.Label, &c.SortOrder, &c.CreatedAt)
	return c, err
}

func (r *Repository) CreateClassification(ctx context.Context, c observations.ObservationClassification) (observations.ObservationClassification, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO observation_classifications (organization_id, label, sort_order)
		VALUES ($1, $2, $3)
		RETURNING `+classificationColumns,
		c.OrganizationID, c.Label, c.SortOrder)
	created, err := scanClassification(row)
	if err != nil {
		return observations.ObservationClassification{}, fmt.Errorf("creating observation classification: %w", err)
	}
	return created, nil
}

func (r *Repository) FindClassificationByID(ctx context.Context, classificationID string) (observations.ObservationClassification, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+classificationColumns+` FROM observation_classifications WHERE id = $1`, classificationID)
	c, err := scanClassification(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return observations.ObservationClassification{}, observations.ErrClassificationNotFound
	}
	if err != nil {
		return observations.ObservationClassification{}, fmt.Errorf("finding observation classification: %w", err)
	}
	return c, nil
}

func (r *Repository) ListClassificationsByOrg(ctx context.Context, organizationID string) ([]observations.ObservationClassification, error) {
	return r.listClassifications(ctx, `WHERE organization_id = $1 ORDER BY sort_order`, organizationID)
}

func (r *Repository) ListPlatformClassifications(ctx context.Context) ([]observations.ObservationClassification, error) {
	return r.listClassifications(ctx, `WHERE organization_id IS NULL ORDER BY sort_order`)
}

func (r *Repository) listClassifications(ctx context.Context, where string, args ...any) ([]observations.ObservationClassification, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+classificationColumns+` FROM observation_classifications `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("listing observation classifications: %w", err)
	}
	defer rows.Close()

	var list []observations.ObservationClassification
	for rows.Next() {
		c, err := scanClassification(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning observation classification: %w", err)
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

func (r *Repository) DeleteClassification(ctx context.Context, classificationID string) error {
	var inUse bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM observations WHERE classification_id = $1)`, classificationID).Scan(&inUse); err != nil {
		return fmt.Errorf("checking classification usage: %w", err)
	}
	if inUse {
		return observations.ErrClassificationInUse
	}

	tag, err := r.pool.Exec(ctx, `DELETE FROM observation_classifications WHERE id = $1`, classificationID)
	if err != nil {
		return fmt.Errorf("deleting observation classification: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return observations.ErrClassificationNotFound
	}
	return nil
}
