// Package postgres is the Postgres adapter for the rbac module (ADR-0016):
// it implements rbac.Repository against the permissions, roles,
// role_permissions, org_memberships, project_memberships, and
// platform_admins tables, and contains no business logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/rbac"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// UserHasOrgPermission joins org_memberships -> roles, and either the
// role's is_owner flag or a matching role_permissions row satisfies it
// (ADR-0025).
func (r *Repository) UserHasOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM org_memberships om
			JOIN roles ro ON ro.id = om.role_id
			WHERE om.user_id = $1::uuid AND om.organization_id = $2::uuid
			AND (
				ro.is_owner
				OR EXISTS (
					SELECT 1 FROM role_permissions rp
					JOIN permissions p ON p.id = rp.permission_id
					WHERE rp.role_id = ro.id AND p.key = $3
				)
			)
		)
	`, userID, organizationID, permissionKey).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking org permission: %w", err)
	}
	return ok, nil
}

// UserHasProjectPermission is UserHasOrgPermission's project-scoped
// counterpart, checked against project_memberships instead.
func (r *Repository) UserHasProjectPermission(ctx context.Context, userID, projectID, permissionKey string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM project_memberships pm
			JOIN roles ro ON ro.id = pm.role_id
			WHERE pm.user_id = $1::uuid AND pm.project_id = $2::uuid AND pm.is_active
			AND (
				ro.is_owner
				OR EXISTS (
					SELECT 1 FROM role_permissions rp
					JOIN permissions p ON p.id = rp.permission_id
					WHERE rp.role_id = ro.id AND p.key = $3
				)
			)
		)
	`, userID, projectID, permissionKey).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking project permission: %w", err)
	}
	return ok, nil
}

// ListUserOrgPermissionKeys is UserHasOrgPermission widened to every key
// at once: an owner's role gets every organization-scope permission key
// in the catalog, anyone else gets exactly their role's role_permissions
// rows, and a non-member gets an empty slice (not an error) — the
// membership itself, not this lookup, is what gates whether a caller may
// even be on the page asking.
func (r *Repository) ListUserOrgPermissionKeys(ctx context.Context, userID, organizationID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT CASE WHEN ro.is_owner
			THEN (SELECT coalesce(array_agg(key), ARRAY[]::text[]) FROM permissions WHERE scope = 'organization')
			ELSE (SELECT coalesce(array_agg(p.key), ARRAY[]::text[]) FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id WHERE rp.role_id = ro.id)
		END
		FROM org_memberships om
		JOIN roles ro ON ro.id = om.role_id
		WHERE om.user_id = $1::uuid AND om.organization_id = $2::uuid
	`, userID, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing org permission keys: %w", err)
	}
	defer rows.Close()

	keys := []string{}
	for rows.Next() {
		if err := rows.Scan(&keys); err != nil {
			return nil, fmt.Errorf("scanning org permission keys: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing org permission keys: %w", err)
	}
	return keys, nil
}

// ListUserProjectPermissionKeys is ListUserOrgPermissionKeys's
// project-scoped counterpart, checked against project_memberships
// instead.
func (r *Repository) ListUserProjectPermissionKeys(ctx context.Context, userID, projectID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT CASE WHEN ro.is_owner
			THEN (SELECT coalesce(array_agg(key), ARRAY[]::text[]) FROM permissions WHERE scope = 'project')
			ELSE (SELECT coalesce(array_agg(p.key), ARRAY[]::text[]) FROM role_permissions rp JOIN permissions p ON p.id = rp.permission_id WHERE rp.role_id = ro.id)
		END
		FROM project_memberships pm
		JOIN roles ro ON ro.id = pm.role_id
		WHERE pm.user_id = $1::uuid AND pm.project_id = $2::uuid AND pm.is_active
	`, userID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing project permission keys: %w", err)
	}
	defer rows.Close()

	keys := []string{}
	for rows.Next() {
		if err := rows.Scan(&keys); err != nil {
			return nil, fmt.Errorf("scanning project permission keys: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing project permission keys: %w", err)
	}
	return keys, nil
}

func (r *Repository) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM platform_admins WHERE user_id = $1::uuid)
	`, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking platform admin: %w", err)
	}
	return ok, nil
}

func (r *Repository) ListPermissions(ctx context.Context) ([]rbac.Permission, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, key, scope, description FROM permissions ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("listing permissions: %w", err)
	}
	defer rows.Close()

	var out []rbac.Permission
	for rows.Next() {
		var p rbac.Permission
		var scope string
		if err := rows.Scan(&p.ID, &p.Key, &scope, &p.Description); err != nil {
			return nil, fmt.Errorf("scanning permission: %w", err)
		}
		p.Scope = rbac.Scope(scope)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repository) CreateCustomRole(ctx context.Context, organizationID string, scope rbac.Scope, name string, permissionKeys []string) (rbac.Role, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return rbac.Role{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var role rbac.Role
	err = tx.QueryRow(ctx, `
		INSERT INTO roles (organization_id, scope, name, is_system, is_owner)
		VALUES ($1::uuid, $2, $3, false, false)
		RETURNING id::text, organization_id::text, scope, name, is_system, is_owner, created_at
	`, organizationID, string(scope), name).Scan(
		&role.ID, &role.OrganizationID, &role.Scope, &role.Name, &role.IsSystem, &role.IsOwner, &role.CreatedAt,
	)
	if err != nil {
		return rbac.Role{}, fmt.Errorf("creating role: %w", err)
	}

	if err := attachPermissions(ctx, tx, role.ID, permissionKeys); err != nil {
		return rbac.Role{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return rbac.Role{}, fmt.Errorf("committing transaction: %w", err)
	}

	role.PermissionKeys = permissionKeys
	return role, nil
}

func (r *Repository) ListCustomRoles(ctx context.Context, organizationID string) ([]rbac.Role, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, organization_id::text, scope, name, is_system, is_owner, created_at
		FROM roles WHERE organization_id = $1::uuid
		ORDER BY created_at
	`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing custom roles: %w", err)
	}
	defer rows.Close()

	var roles []rbac.Role
	for rows.Next() {
		var role rbac.Role
		if err := rows.Scan(&role.ID, &role.OrganizationID, &role.Scope, &role.Name, &role.IsSystem, &role.IsOwner, &role.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning role: %w", err)
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range roles {
		keys, err := r.permissionKeysForRole(ctx, roles[i].ID)
		if err != nil {
			return nil, err
		}
		roles[i].PermissionKeys = keys
	}
	return roles, nil
}

func (r *Repository) ListRolesForScope(ctx context.Context, organizationID string, scope rbac.Scope) ([]rbac.Role, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, organization_id::text, scope, name, is_system, is_owner, created_at
		FROM roles
		WHERE scope = $1 AND (organization_id = $2::uuid OR organization_id IS NULL)
		ORDER BY is_system DESC, created_at
	`, string(scope), organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing assignable roles: %w", err)
	}
	defer rows.Close()

	var roles []rbac.Role
	for rows.Next() {
		var role rbac.Role
		var orgID *string
		if err := rows.Scan(&role.ID, &orgID, &role.Scope, &role.Name, &role.IsSystem, &role.IsOwner, &role.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning role: %w", err)
		}
		if orgID != nil {
			role.OrganizationID = *orgID
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range roles {
		keys, err := r.permissionKeysForRole(ctx, roles[i].ID)
		if err != nil {
			return nil, err
		}
		roles[i].PermissionKeys = keys
	}
	return roles, nil
}

func (r *Repository) FindRoleByID(ctx context.Context, roleID string) (rbac.Role, error) {
	var role rbac.Role
	var orgID *string
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, organization_id::text, scope, name, is_system, is_owner, created_at
		FROM roles WHERE id = $1::uuid
	`, roleID).Scan(&role.ID, &orgID, &role.Scope, &role.Name, &role.IsSystem, &role.IsOwner, &role.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return rbac.Role{}, rbac.ErrRoleNotFound
		}
		return rbac.Role{}, fmt.Errorf("finding role: %w", err)
	}
	if orgID != nil {
		role.OrganizationID = *orgID
	}

	keys, err := r.permissionKeysForRole(ctx, role.ID)
	if err != nil {
		return rbac.Role{}, err
	}
	role.PermissionKeys = keys
	return role, nil
}

func (r *Repository) UpdateCustomRole(ctx context.Context, roleID, name string, permissionKeys []string) (rbac.Role, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return rbac.Role{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `UPDATE roles SET name = $2 WHERE id = $1::uuid`, roleID, name); err != nil {
		return rbac.Role{}, fmt.Errorf("updating role name: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1::uuid`, roleID); err != nil {
		return rbac.Role{}, fmt.Errorf("clearing role permissions: %w", err)
	}
	if err := attachPermissions(ctx, tx, roleID, permissionKeys); err != nil {
		return rbac.Role{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return rbac.Role{}, fmt.Errorf("committing transaction: %w", err)
	}

	return r.FindRoleByID(ctx, roleID)
}

func (r *Repository) DeleteCustomRole(ctx context.Context, roleID string) error {
	var inUse bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM org_memberships WHERE role_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM project_memberships WHERE role_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM project_organizations WHERE ceiling_role_id = $1::uuid)
	`, roleID).Scan(&inUse)
	if err != nil {
		return fmt.Errorf("checking role usage: %w", err)
	}
	if inUse {
		return rbac.ErrRoleInUse
	}

	if _, err := r.pool.Exec(ctx, `DELETE FROM roles WHERE id = $1::uuid`, roleID); err != nil {
		return fmt.Errorf("deleting role: %w", err)
	}
	return nil
}

func (r *Repository) permissionKeysForRole(ctx context.Context, roleID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT p.key FROM role_permissions rp
		JOIN permissions p ON p.id = rp.permission_id
		WHERE rp.role_id = $1::uuid
		ORDER BY p.key
	`, roleID)
	if err != nil {
		return nil, fmt.Errorf("listing role permissions: %w", err)
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scanning permission key: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func attachPermissions(ctx context.Context, tx pgx.Tx, roleID string, permissionKeys []string) error {
	for _, key := range permissionKeys {
		_, err := tx.Exec(ctx, `
			INSERT INTO role_permissions (role_id, permission_id)
			SELECT $1::uuid, id FROM permissions WHERE key = $2
		`, roleID, key)
		if err != nil {
			return fmt.Errorf("attaching permission %s: %w", key, err)
		}
	}
	return nil
}
