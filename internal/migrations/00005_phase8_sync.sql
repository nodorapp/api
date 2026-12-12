-- +goose Up

-- ADR-0003: pull is driven by an incremental *version* cursor, not a
-- device timestamp (device clocks drift). A single shared sequence
-- gives one strictly-ordered cursor across every pullable entity type,
-- which a per-table timestamp or per-table sequence couldn't: the
-- generic pull endpoint (Phase 8) returns a page mixing entity types in
-- one feed, and the client's next cursor is just "the highest sync_seq
-- it has seen."
CREATE SEQUENCE sync_seq;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION set_sync_seq() RETURNS TRIGGER AS $$
BEGIN
  NEW.sync_seq = nextval('sync_seq');
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

ALTER TABLE projects ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE observations ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE documents ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE checklists ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE minutes ADD COLUMN sync_seq BIGINT NOT NULL DEFAULT 0;

CREATE INDEX idx_projects_sync_seq ON projects (sync_seq);
CREATE INDEX idx_observations_sync_seq ON observations (sync_seq);
CREATE INDEX idx_documents_sync_seq ON documents (sync_seq);
CREATE INDEX idx_checklists_sync_seq ON checklists (sync_seq);
CREATE INDEX idx_minutes_sync_seq ON minutes (sync_seq);

CREATE TRIGGER trg_projects_sync_seq BEFORE INSERT OR UPDATE ON projects
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();
CREATE TRIGGER trg_observations_sync_seq BEFORE INSERT OR UPDATE ON observations
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();
CREATE TRIGGER trg_documents_sync_seq BEFORE INSERT OR UPDATE ON documents
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();
CREATE TRIGGER trg_checklists_sync_seq BEFORE INSERT OR UPDATE ON checklists
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();
CREATE TRIGGER trg_minutes_sync_seq BEFORE INSERT OR UPDATE ON minutes
  FOR EACH ROW EXECUTE FUNCTION set_sync_seq();

-- A checklist's own row doesn't change when one of its items is filled
-- in, but the pull feed is per-aggregate (a checklist pulls with its
-- items embedded, not as separate rows) — so filling an item must still
-- advance the checklist's own sync_seq, or that change would never
-- surface to a pulling client.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION bump_checklist_sync_seq() RETURNS TRIGGER AS $$
BEGIN
  UPDATE checklists SET sync_seq = nextval('sync_seq') WHERE id = NEW.checklist_id;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_checklist_items_bump_sync_seq AFTER INSERT OR UPDATE ON checklist_items
  FOR EACH ROW EXECUTE FUNCTION bump_checklist_sync_seq();

-- Push's idempotency_key (ADR-0003): a client-generated token per
-- mutation attempt, independent of the entity's own (server-assigned)
-- id, so a retried push after a dropped response doesn't re-apply the
-- same mutation twice. Mirrors webhook_events' own (provider, event_id)
-- idempotency pattern, scoped to (user_id, idempotency_key) instead.
CREATE TABLE sync_mutations (
    id              BIGSERIAL PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES users(id),
    idempotency_key TEXT NOT NULL,
    entity_type     TEXT NOT NULL,
    server_id       UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, idempotency_key)
);

-- +goose Down

DROP TABLE IF EXISTS sync_mutations CASCADE;
DROP TRIGGER IF EXISTS trg_checklist_items_bump_sync_seq ON checklist_items;
DROP FUNCTION IF EXISTS bump_checklist_sync_seq();
DROP TRIGGER IF EXISTS trg_minutes_sync_seq ON minutes;
DROP TRIGGER IF EXISTS trg_checklists_sync_seq ON checklists;
DROP TRIGGER IF EXISTS trg_documents_sync_seq ON documents;
DROP TRIGGER IF EXISTS trg_observations_sync_seq ON observations;
DROP TRIGGER IF EXISTS trg_projects_sync_seq ON projects;
DROP FUNCTION IF EXISTS set_sync_seq();
ALTER TABLE minutes DROP COLUMN IF EXISTS sync_seq;
ALTER TABLE checklists DROP COLUMN IF EXISTS sync_seq;
ALTER TABLE documents DROP COLUMN IF EXISTS sync_seq;
ALTER TABLE observations DROP COLUMN IF EXISTS sync_seq;
ALTER TABLE projects DROP COLUMN IF EXISTS sync_seq;
DROP SEQUENCE IF EXISTS sync_seq;
