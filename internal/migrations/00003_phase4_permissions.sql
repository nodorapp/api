-- +goose Up

-- ADR-0025's permission catalog grows as the backend defines endpoints
-- (see the seed comment in 00001, and 00002's precedent). Phase 4 needs a
-- project-scoped permission for linking/unlinking organizations to a
-- project (project_organizations) and for managing who's on the project's
-- team (project_memberships) — neither action had a catalog entry.
INSERT INTO permissions (key, scope, description) VALUES
  ('project.manage_team', 'project', 'Vincular/desvincular organizaciones y gestionar membresías del proyecto')
ON CONFLICT DO NOTHING;

-- Only 'manager' (full operational control within a project, per 00001's
-- own seed comment) gets it — collaborator/inspector/observer are
-- deliberately not team administrators.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'project' AND r.name = 'manager' AND r.organization_id IS NULL
  AND p.key = 'project.manage_team'
ON CONFLICT DO NOTHING;

-- +goose Down

DELETE FROM role_permissions WHERE permission_id IN (
  SELECT id FROM permissions WHERE key = 'project.manage_team'
);
DELETE FROM permissions WHERE key = 'project.manage_team';
