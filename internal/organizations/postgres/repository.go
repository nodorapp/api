// Package postgres is the Postgres adapter for the organizations module
// (ADR-0016): it implements organizations.Repository against the
// organizations, users, org_memberships, project_memberships, invites, and
// platform_admins tables, and contains no business logic of its own.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/organizations"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) CreateOrganizationWithOwner(ctx context.Context, ownerUserID, name, taxID string) (organizations.Organization, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return organizations.Organization{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var org organizations.Organization
	err = tx.QueryRow(ctx, `
		INSERT INTO organizations (name, tax_id)
		VALUES ($1, nullif($2, ''))
		RETURNING id::text, name, coalesce(tax_id, ''), coalesce(stripe_customer_id, ''), settings, created_at, updated_at
	`, name, taxID).Scan(&org.ID, &org.Name, &org.TaxID, &org.StripeCustomerID, &org.Settings, &org.CreatedAt, &org.UpdatedAt)
	if err != nil {
		return organizations.Organization{}, fmt.Errorf("creating organization: %w", err)
	}

	var ownerRoleID string
	err = tx.QueryRow(ctx, `
		SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = 'organization' AND name = 'owner'
	`).Scan(&ownerRoleID)
	if err != nil {
		return organizations.Organization{}, fmt.Errorf("finding system owner role: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO org_memberships (organization_id, user_id, role_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid)
	`, org.ID, ownerUserID, ownerRoleID)
	if err != nil {
		return organizations.Organization{}, fmt.Errorf("creating owner membership: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return organizations.Organization{}, fmt.Errorf("committing transaction: %w", err)
	}

	return org, nil
}

func (r *Repository) FindOrganizationByID(ctx context.Context, organizationID string) (organizations.Organization, error) {
	var org organizations.Organization
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, name, coalesce(tax_id, ''), coalesce(stripe_customer_id, ''), settings, created_at, updated_at
		FROM organizations WHERE id = $1::uuid AND deleted_at IS NULL
	`, organizationID).Scan(&org.ID, &org.Name, &org.TaxID, &org.StripeCustomerID, &org.Settings, &org.CreatedAt, &org.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.Organization{}, organizations.ErrOrganizationNotFound
		}
		return organizations.Organization{}, fmt.Errorf("finding organization: %w", err)
	}
	return org, nil
}

func (r *Repository) UpdateOrganization(ctx context.Context, organizationID, name, taxID string, settings []byte) (organizations.Organization, error) {
	var org organizations.Organization
	err := r.pool.QueryRow(ctx, `
		UPDATE organizations SET name = $2, tax_id = nullif($3, ''), settings = $4::jsonb
		WHERE id = $1::uuid AND deleted_at IS NULL
		RETURNING id::text, name, coalesce(tax_id, ''), coalesce(stripe_customer_id, ''), settings, created_at, updated_at
	`, organizationID, name, taxID, settings).Scan(&org.ID, &org.Name, &org.TaxID, &org.StripeCustomerID, &org.Settings, &org.CreatedAt, &org.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.Organization{}, organizations.ErrOrganizationNotFound
		}
		return organizations.Organization{}, fmt.Errorf("updating organization: %w", err)
	}
	return org, nil
}

func (r *Repository) SoftDeleteOrganization(ctx context.Context, organizationID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE organizations SET deleted_at = now() WHERE id = $1::uuid AND deleted_at IS NULL
	`, organizationID)
	if err != nil {
		return fmt.Errorf("deleting organization: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return organizations.ErrOrganizationNotFound
	}
	return nil
}

func (r *Repository) ListOrganizationsByUser(ctx context.Context, userID string) ([]organizations.Organization, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT o.id::text, o.name, coalesce(o.tax_id, ''), coalesce(o.stripe_customer_id, ''), o.created_at, o.updated_at
		FROM organizations o
		JOIN org_memberships om ON om.organization_id = o.id
		WHERE om.user_id = $1::uuid AND o.deleted_at IS NULL
		ORDER BY o.created_at
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing organizations: %w", err)
	}
	defer rows.Close()

	var out []organizations.Organization
	for rows.Next() {
		var org organizations.Organization
		if err := rows.Scan(&org.ID, &org.Name, &org.TaxID, &org.StripeCustomerID, &org.CreatedAt, &org.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scanning organization: %w", err)
		}
		out = append(out, org)
	}
	return out, rows.Err()
}

const membershipColumns = `
	om.id::text, om.organization_id::text, om.user_id::text,
	u.email, u.display_name, om.role_id::text, ro.name, ro.is_owner,
	coalesce(om.invited_by::text, ''), om.created_at
`

func (r *Repository) FindMembership(ctx context.Context, organizationID, userID string) (organizations.Membership, error) {
	var m organizations.Membership
	err := r.pool.QueryRow(ctx, `
		SELECT `+membershipColumns+`
		FROM org_memberships om
		JOIN users u ON u.id = om.user_id
		JOIN roles ro ON ro.id = om.role_id
		WHERE om.organization_id = $1::uuid AND om.user_id = $2::uuid
	`, organizationID, userID).Scan(&m.ID, &m.OrganizationID, &m.UserID, &m.UserEmail, &m.UserName,
		&m.RoleID, &m.RoleName, &m.IsOwner, &m.InvitedBy, &m.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.Membership{}, organizations.ErrNotAMember
		}
		return organizations.Membership{}, fmt.Errorf("finding membership: %w", err)
	}
	return m, nil
}

func (r *Repository) ListMemberships(ctx context.Context, organizationID string) ([]organizations.Membership, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+membershipColumns+`
		FROM org_memberships om
		JOIN users u ON u.id = om.user_id
		JOIN roles ro ON ro.id = om.role_id
		WHERE om.organization_id = $1::uuid
		ORDER BY om.created_at
	`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing memberships: %w", err)
	}
	defer rows.Close()

	var out []organizations.Membership
	for rows.Next() {
		var m organizations.Membership
		if err := rows.Scan(&m.ID, &m.OrganizationID, &m.UserID, &m.UserEmail, &m.UserName,
			&m.RoleID, &m.RoleName, &m.IsOwner, &m.InvitedBy, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning membership: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repository) UpdateMembershipRole(ctx context.Context, organizationID, userID, roleID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE org_memberships SET role_id = $3::uuid
		WHERE organization_id = $1::uuid AND user_id = $2::uuid
	`, organizationID, userID, roleID)
	if err != nil {
		return fmt.Errorf("updating membership role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return organizations.ErrMemberNotFound
	}
	return nil
}

func (r *Repository) DeleteMembership(ctx context.Context, organizationID, userID string) error {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM org_memberships WHERE organization_id = $1::uuid AND user_id = $2::uuid
	`, organizationID, userID)
	if err != nil {
		return fmt.Errorf("deleting membership: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return organizations.ErrMemberNotFound
	}
	return nil
}

func (r *Repository) FindUserProfile(ctx context.Context, userID string) (organizations.UserProfile, error) {
	var p organizations.UserProfile
	err := r.pool.QueryRow(ctx, `
		SELECT id::text, email, display_name, coalesce(phone, ''), coalesce(avatar_url, ''),
			coalesce(current_organization_id::text, ''), coalesce(timezone, '')
		FROM users WHERE id = $1::uuid AND deleted_at IS NULL
	`, userID).Scan(&p.ID, &p.Email, &p.DisplayName, &p.Phone, &p.AvatarURL, &p.CurrentOrganizationID, &p.Timezone)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.UserProfile{}, organizations.ErrUserNotFound
		}
		return organizations.UserProfile{}, fmt.Errorf("finding user profile: %w", err)
	}
	return p, nil
}

func (r *Repository) UpdateUserProfile(ctx context.Context, userID, displayName, phone, avatarURL, currentOrganizationID, timezone string) (organizations.UserProfile, error) {
	var p organizations.UserProfile
	err := r.pool.QueryRow(ctx, `
		UPDATE users SET display_name = $2, phone = nullif($3, ''), avatar_url = nullif($4, ''),
			current_organization_id = nullif($5, '')::uuid, timezone = nullif($6, '')
		WHERE id = $1::uuid AND deleted_at IS NULL
		RETURNING id::text, email, display_name, coalesce(phone, ''), coalesce(avatar_url, ''),
			coalesce(current_organization_id::text, ''), coalesce(timezone, '')
	`, userID, displayName, phone, avatarURL, currentOrganizationID, timezone).
		Scan(&p.ID, &p.Email, &p.DisplayName, &p.Phone, &p.AvatarURL, &p.CurrentOrganizationID, &p.Timezone)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.UserProfile{}, organizations.ErrUserNotFound
		}
		return organizations.UserProfile{}, fmt.Errorf("updating user profile: %w", err)
	}
	return p, nil
}

func (r *Repository) SetCurrentOrganization(ctx context.Context, userID, organizationID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET current_organization_id = $2::uuid WHERE id = $1::uuid AND deleted_at IS NULL
	`, userID, organizationID)
	if err != nil {
		return fmt.Errorf("setting current organization: %w", err)
	}
	return nil
}

// SoftDeleteUser sets deleted_at only (ADR-0042) — memberships and
// solely-owned organizations are untouched here, so a reactivating
// login restores the account exactly as it was. See the Repository
// interface doc in internal/organizations/ports.go.
func (r *Repository) SoftDeleteUser(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE users SET deleted_at = now() WHERE id = $1::uuid`, userID)
	if err != nil {
		return fmt.Errorf("soft-deleting user: %w", err)
	}
	return nil
}

// AnonymizeUser scrubs this row's PII and frees its firebase_uid/email
// for reuse by overwriting them with placeholders derived from the
// user's own (non-identifying) id, rather than clearing them — both
// columns are NOT NULL (00001_initial_schema.sql), and a placeholder
// keeps them unique without a sentinel value every anonymized row
// would collide on.
func (r *Repository) AnonymizeUser(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET
			firebase_uid = 'deleted-' || id::text,
			email = 'deleted-' || id::text || '@deleted.nodora.invalid',
			display_name = 'Deleted user',
			phone = NULL,
			avatar_url = NULL,
			anonymized_at = now()
		WHERE id = $1::uuid
	`, userID)
	if err != nil {
		return fmt.Errorf("anonymizing user: %w", err)
	}
	return nil
}

// ListUsersDeletedBefore is the purge sweep's worklist: every
// not-yet-anonymized user whose grace period (ADR-0042) has lapsed as
// of cutoff.
func (r *Repository) ListUsersDeletedBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text FROM users WHERE deleted_at IS NOT NULL AND deleted_at <= $1 AND anonymized_at IS NULL
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("listing users deleted before cutoff: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning deleted user id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *Repository) FindSystemRoleID(ctx context.Context, scope, name string) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		SELECT id::text FROM roles WHERE organization_id IS NULL AND scope = $1 AND name = $2
	`, scope, name).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", organizations.ErrSystemRoleNotFound
		}
		return "", fmt.Errorf("finding system role: %w", err)
	}
	return id, nil
}

func (r *Repository) FindOwnerUserID(ctx context.Context, organizationID string) (string, error) {
	var userID string
	err := r.pool.QueryRow(ctx, `
		SELECT om.user_id::text
		FROM org_memberships om
		JOIN roles ro ON ro.id = om.role_id
		WHERE om.organization_id = $1::uuid AND ro.is_owner = true
		LIMIT 1
	`, organizationID).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", organizations.ErrOwnerNotFound
		}
		return "", fmt.Errorf("finding organization owner: %w", err)
	}
	return userID, nil
}

func (r *Repository) CreateInvite(ctx context.Context, inv organizations.Invite) (organizations.Invite, error) {
	scopesJSON, err := json.Marshal(toJSONScopes(inv.ProjectScopes))
	if err != nil {
		return organizations.Invite{}, fmt.Errorf("encoding project scopes: %w", err)
	}

	var out organizations.Invite
	var scopesRaw []byte
	err = r.pool.QueryRow(ctx, `
		INSERT INTO invites (organization_id, email, role_id, project_scopes, sender_id, token, expires_at)
		VALUES ($1::uuid, $2, $3::uuid, $4::jsonb, $5::uuid, $6, $7)
		RETURNING id::text, organization_id::text, email, role_id::text, project_scopes,
			sender_id::text, token, expires_at, accepted_at, created_at
	`, inv.OrganizationID, inv.Email, inv.RoleID, scopesJSON, inv.SenderID, inv.Token, inv.ExpiresAt).Scan(
		&out.ID, &out.OrganizationID, &out.Email, &out.RoleID, &scopesRaw,
		&out.SenderID, &out.Token, &out.ExpiresAt, &out.AcceptedAt, &out.CreatedAt,
	)
	if err != nil {
		return organizations.Invite{}, fmt.Errorf("creating invite: %w", err)
	}
	if out.ProjectScopes, err = fromJSONScopes(scopesRaw); err != nil {
		return organizations.Invite{}, err
	}
	return out, nil
}

const inviteColumns = `
	id::text, organization_id::text, email, role_id::text, project_scopes,
	sender_id::text, token, expires_at, accepted_at, created_at
`

func (r *Repository) FindInviteByToken(ctx context.Context, token string) (organizations.Invite, error) {
	var out organizations.Invite
	var scopesRaw []byte
	err := r.pool.QueryRow(ctx, `SELECT `+inviteColumns+` FROM invites WHERE token = $1`, token).Scan(
		&out.ID, &out.OrganizationID, &out.Email, &out.RoleID, &scopesRaw,
		&out.SenderID, &out.Token, &out.ExpiresAt, &out.AcceptedAt, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return organizations.Invite{}, organizations.ErrInviteNotFound
		}
		return organizations.Invite{}, fmt.Errorf("finding invite: %w", err)
	}
	if out.ProjectScopes, err = fromJSONScopes(scopesRaw); err != nil {
		return organizations.Invite{}, err
	}
	return out, nil
}

func (r *Repository) ListPendingInvites(ctx context.Context, organizationID string) ([]organizations.Invite, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+inviteColumns+` FROM invites
		WHERE organization_id = $1::uuid AND accepted_at IS NULL
		ORDER BY created_at
	`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("listing invites: %w", err)
	}
	defer rows.Close()

	var out []organizations.Invite
	for rows.Next() {
		var inv organizations.Invite
		var scopesRaw []byte
		if err := rows.Scan(&inv.ID, &inv.OrganizationID, &inv.Email, &inv.RoleID, &scopesRaw,
			&inv.SenderID, &inv.Token, &inv.ExpiresAt, &inv.AcceptedAt, &inv.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning invite: %w", err)
		}
		if inv.ProjectScopes, err = fromJSONScopes(scopesRaw); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (r *Repository) MarkInviteAccepted(ctx context.Context, inviteID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE invites SET accepted_at = now() WHERE id = $1::uuid`, inviteID)
	if err != nil {
		return fmt.Errorf("marking invite accepted: %w", err)
	}
	return nil
}

func (r *Repository) DeleteInvite(ctx context.Context, organizationID, inviteID string) error {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM invites WHERE id = $1::uuid AND organization_id = $2::uuid
	`, inviteID, organizationID)
	if err != nil {
		return fmt.Errorf("deleting invite: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return organizations.ErrInviteNotFound
	}
	return nil
}

func (r *Repository) AddOrgMembership(ctx context.Context, organizationID, userID, roleID, invitedBy string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO org_memberships (organization_id, user_id, role_id, invited_by)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid)
	`, organizationID, userID, roleID, invitedBy)
	if err != nil {
		return fmt.Errorf("inserting org membership: %w", err)
	}
	return nil
}

func (r *Repository) AddProjectMembership(ctx context.Context, projectID, organizationID, userID, roleID string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO project_memberships (project_id, user_id, organization_id, role_id)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid)
	`, projectID, userID, organizationID, roleID)
	if err != nil {
		return fmt.Errorf("inserting project membership: %w", err)
	}
	return nil
}

func (r *Repository) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform_admins WHERE user_id = $1::uuid)`, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking platform admin: %w", err)
	}
	return ok, nil
}

func (r *Repository) ListPlatformAdmins(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT user_id::text FROM platform_admins ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing platform admins: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning platform admin: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Repository) AddPlatformAdmin(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO platform_admins (user_id) VALUES ($1::uuid) ON CONFLICT DO NOTHING
	`, userID)
	if err != nil {
		return fmt.Errorf("adding platform admin: %w", err)
	}
	return nil
}

func (r *Repository) RemovePlatformAdmin(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM platform_admins WHERE user_id = $1::uuid`, userID)
	if err != nil {
		return fmt.Errorf("removing platform admin: %w", err)
	}
	return nil
}

func (r *Repository) CountPlatformAdmins(ctx context.Context) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM platform_admins`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting platform admins: %w", err)
	}
	return count, nil
}

// jsonScope mirrors organizations.ProjectScope for JSON (de)serialization
// into invites.project_scopes.
type jsonScope struct {
	ProjectID string `json:"project_id"`
	RoleID    string `json:"role_id"`
}

func toJSONScopes(scopes []organizations.ProjectScope) []jsonScope {
	out := make([]jsonScope, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, jsonScope{ProjectID: s.ProjectID, RoleID: s.RoleID})
	}
	return out
}

func fromJSONScopes(raw []byte) ([]organizations.ProjectScope, error) {
	var decoded []jsonScope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, fmt.Errorf("decoding project scopes: %w", err)
		}
	}
	out := make([]organizations.ProjectScope, 0, len(decoded))
	for _, s := range decoded {
		out = append(out, organizations.ProjectScope{ProjectID: s.ProjectID, RoleID: s.RoleID})
	}
	return out, nil
}
