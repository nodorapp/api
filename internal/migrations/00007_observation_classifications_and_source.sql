-- +goose Up

-- observations.classification was a bare SMALLINT 1-5, so changing what
-- the levels mean (their count, their labels) meant a schema migration.
-- It wasn't needed yet, but it's cheap to fix now while there's no real
-- data depending on the old shape: a real table, organization_id NULL
-- meaning a platform-wide default (same convention checklist_templates'
-- master/is_master split already uses), one org's own rows otherwise.
CREATE TABLE observation_classifications (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
    label           TEXT NOT NULL,
    sort_order      SMALLINT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_observation_classifications_org ON observation_classifications (organization_id);

-- The platform-wide default list every organization sees until (if ever,
-- on a paid plan) it defines its own — carries the old 1-5 scale's
-- meaning forward as labels instead of bare numbers.
INSERT INTO observation_classifications (organization_id, label, sort_order) VALUES
  (NULL, 'Informative', 1),
  (NULL, 'Minor',       2),
  (NULL, 'Moderate',    3),
  (NULL, 'Major',       4),
  (NULL, 'Critical',    5);

ALTER TABLE observations ADD COLUMN classification_id UUID REFERENCES observation_classifications(id);

UPDATE observations o
SET classification_id = oc.id
FROM observation_classifications oc
WHERE oc.organization_id IS NULL AND oc.sort_order = o.classification;

ALTER TABLE observations DROP COLUMN classification;

-- Mirrors media_assets.uploaded_from: which client created the
-- observation itself (not just a photo on it). An admin can already
-- tell a photo's origin per-asset; this makes the same distinction on
-- the observation row, where a mobile one is expected to carry real
-- latitude/longitude and a web one generally won't — together, that's
-- the evidence an org/project admin has that field work actually
-- happened on site, not just that a record exists.
ALTER TABLE observations ADD COLUMN created_from TEXT NOT NULL DEFAULT 'mobile' CHECK (created_from IN ('mobile','web'));

INSERT INTO permissions (key, scope, description) VALUES
  ('observation_classification.manage', 'organization', 'Crear/editar las clasificaciones de observación propias de la organización')
ON CONFLICT DO NOTHING;

-- Defining the organization's own classification scale is an
-- administrative/configuration action (and, per ADR-0010's plan_features,
-- gated to paid plans at the service layer), not everyday field content —
-- so unlike checklist_template.manage this doesn't also go to 'member'.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'organization' AND r.name = 'admin' AND r.organization_id IS NULL
  AND p.key = 'observation_classification.manage'
ON CONFLICT DO NOTHING;

-- Custom classifications are a Pro-plan feature (ADR-0010's generic
-- plan_features mechanism); Free stays on the platform-wide default list.
INSERT INTO plan_features (plan_id, feature_key, feature_value)
SELECT id, 'custom_observation_classifications', 'true'::jsonb FROM plans WHERE slug = 'pro'
ON CONFLICT DO NOTHING;

-- +goose Down

DELETE FROM plan_features WHERE feature_key = 'custom_observation_classifications';

DELETE FROM role_permissions WHERE permission_id IN (
  SELECT id FROM permissions WHERE key = 'observation_classification.manage'
);
DELETE FROM permissions WHERE key = 'observation_classification.manage';

ALTER TABLE observations DROP COLUMN created_from;

ALTER TABLE observations ADD COLUMN classification SMALLINT CHECK (classification BETWEEN 1 AND 5);

UPDATE observations o
SET classification = oc.sort_order
FROM observation_classifications oc
WHERE oc.id = o.classification_id;

ALTER TABLE observations DROP COLUMN classification_id;

DROP TABLE observation_classifications;
