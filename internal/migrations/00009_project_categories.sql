-- +goose Up

-- A project's category (construction, mining, roads, ...) is platform-wide
-- (every organization sees the same list, so platform-admin statistics
-- stay meaningful) and dynamic (platform admins add/remove entries here
-- instead of a CHECK constraint needing a migration each time).
CREATE TABLE project_categories (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    label      TEXT NOT NULL,
    sort_order SMALLINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO project_categories (label, sort_order) VALUES
  ('Construction',        1),
  ('Mining',               2),
  ('Roads / Highways',     3),
  ('Installations',        4),
  ('Infrastructure',       5),
  ('Energy',               6),
  ('Water / Sanitation',   7),
  ('Industrial',           8),
  ('Residential',          9),
  ('Other',               10);

-- Nullable: existing projects start uncategorized rather than forcing a
-- retroactive backfill, and ON DELETE RESTRICT (the default) means a
-- category can't be dropped out from under projects that still reference
-- it — Service.DeleteProjectCategory checks this itself first, for a
-- friendlier error than a raw FK violation.
ALTER TABLE projects ADD COLUMN category_id UUID REFERENCES project_categories(id);

-- +goose Down

ALTER TABLE projects DROP COLUMN category_id;
DROP TABLE project_categories;
