-- +goose Up

-- ADR-0025's permission catalog is "filled in as the backend defines its
-- endpoints" (see the seed comment in 00001). Phase 3 adds the first two
-- endpoints that mutate an organization itself, so the catalog grows here.
INSERT INTO permissions (key, scope, description) VALUES
  ('organization.update', 'organization', 'Editar nombre/datos fiscales/settings de la organización'),
  ('organization.delete', 'organization', 'Eliminar (soft-delete) la organización')
ON CONFLICT DO NOTHING;

-- admin gets organization.update, same as every other non-owner-reserved
-- permission (00001's admin seed excludes only billing.manage/role.manage).
-- organization.delete is intentionally NOT granted here: destroying the
-- organization is owner-only, the same reservation already made for
-- billing.manage and role.manage.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'organization' AND r.name = 'admin' AND r.organization_id IS NULL
  AND p.key = 'organization.update'
ON CONFLICT DO NOTHING;

-- +goose Down

DELETE FROM role_permissions WHERE permission_id IN (
  SELECT id FROM permissions WHERE key IN ('organization.update', 'organization.delete')
);
DELETE FROM permissions WHERE key IN ('organization.update', 'organization.delete');
