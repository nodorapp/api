-- +goose Up

-- Freshness/attribution for a project's location: a bare latitude/
-- longitude is last-write-wins with no way to tell an admin *when* or
-- *by whom* it was confirmed. Set only by projects.Service.ConfirmLocation
-- (never by the generic CreateProject/UpdateProject path).
ALTER TABLE projects ADD COLUMN location_recorded_at TIMESTAMPTZ;
ALTER TABLE projects ADD COLUMN location_recorded_by UUID REFERENCES users(id);

-- project_progress_snapshots predates ADR-0031's sync_seq mechanism
-- (00005_phase8_sync.sql) and isn't one of its five aggregates. It needs
-- its own sync_seq to be pulled as a flat, independently-syncable entity
-- type (project_progress_snapshot) — unlike checklist_items, a snapshot
-- can't ride along embedded in its parent project's pull payload, since
-- the project row itself has no field that changes when a snapshot is
-- added. No "bump the parent project's sync_seq" trigger is needed here
-- for that same reason.
ALTER TABLE project_progress_snapshots ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;
CREATE INDEX idx_project_progress_snapshots_sync_seq ON project_progress_snapshots (sync_seq);

CREATE TRIGGER trg_project_progress_snapshots_sync_seq BEFORE INSERT ON project_progress_snapshots
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();

-- New permissions, deliberately separate from project.update: the people
-- realistically on-site to confirm a location or log ground-truth
-- progress are field roles (collaborator/inspector), not only a project
-- manager.
INSERT INTO permissions (key, scope, description) VALUES
  ('project.confirm_location', 'project', 'Confirmar la ubicación GPS de un proyecto'),
  ('project.log_progress',     'project', 'Registrar un avance de progreso del proyecto')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'project' AND r.name IN ('manager', 'collaborator', 'inspector') AND r.organization_id IS NULL
  AND p.key IN ('project.confirm_location', 'project.log_progress')
ON CONFLICT DO NOTHING;

-- +goose Down

DELETE FROM role_permissions WHERE permission_id IN (
  SELECT id FROM permissions WHERE key IN ('project.confirm_location', 'project.log_progress')
);
DELETE FROM permissions WHERE key IN ('project.confirm_location', 'project.log_progress');

DROP TRIGGER IF EXISTS trg_project_progress_snapshots_sync_seq ON project_progress_snapshots;
DROP INDEX IF EXISTS idx_project_progress_snapshots_sync_seq;
ALTER TABLE project_progress_snapshots DROP COLUMN IF EXISTS sync_seq;

ALTER TABLE projects DROP COLUMN IF EXISTS location_recorded_by;
ALTER TABLE projects DROP COLUMN IF EXISTS location_recorded_at;
