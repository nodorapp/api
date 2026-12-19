-- +goose Up

-- ADR-0042: deleted_at already exists (00001); anonymized_at marks the
-- separate, later moment the purge sweep actually scrubbed this row's
-- PII, once the 30-day recovery grace period has lapsed. NULL means
-- "not purged yet" — either never deleted, or deleted but still within
-- the grace window.
ALTER TABLE users ADD COLUMN anonymized_at TIMESTAMPTZ;

-- +goose Down

ALTER TABLE users DROP COLUMN anonymized_at;
