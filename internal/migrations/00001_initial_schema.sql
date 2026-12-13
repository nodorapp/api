-- =====================================================================
-- Project supervision — Postgres schema (reconciled against ADRs
-- 0001-0028 and against the real v0.1.3 / Bitácora Digital dump).
-- Generated 2026-12-11. First goose migration (ADR-0017).
-- =====================================================================

-- +goose Up

CREATE EXTENSION IF NOT EXISTS pgcrypto;  -- gen_random_uuid()
CREATE EXTENSION IF NOT EXISTS citext;    -- email case-insensitive

-- ---------------------------------------------------------------------
-- Organizations and users
-- ---------------------------------------------------------------------

CREATE TABLE organizations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                TEXT NOT NULL,
    tax_id              TEXT,
    stripe_customer_id  TEXT UNIQUE,
    settings            JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at          TIMESTAMPTZ
);
CREATE INDEX idx_organizations_active ON organizations (id) WHERE deleted_at IS NULL;

-- ADR-0029: Firebase Auth is the identity provider; firebase_uid is
-- the link — no password is issued or stored here.
CREATE TABLE users (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    firebase_uid            TEXT NOT NULL UNIQUE,
    email                   CITEXT NOT NULL UNIQUE,
    display_name            TEXT NOT NULL,
    phone                   TEXT,
    avatar_url              TEXT,
    current_organization_id UUID REFERENCES organizations(id) ON DELETE SET NULL,
    last_login_at           TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at              TIMESTAMPTZ
);

-- ---------------------------------------------------------------------
-- ADR-0025: scoped permission catalog and roles
-- ---------------------------------------------------------------------

-- Fixed catalog, seeded by migration, never editable by organizations.
CREATE TABLE permissions (
    id          SMALLSERIAL PRIMARY KEY,
    key         TEXT NOT NULL UNIQUE,              -- ej. 'project.create'
    scope       TEXT NOT NULL CHECK (scope IN ('organization','project')),
    description TEXT NOT NULL
);

-- organization_id NULL = system role (available to any org).
-- organization_id not null = that organization's custom role.
CREATE TABLE roles (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID REFERENCES organizations(id) ON DELETE CASCADE,
    scope           TEXT NOT NULL CHECK (scope IN ('organization','project')),
    name            TEXT NOT NULL,
    is_system       BOOLEAN NOT NULL DEFAULT false,
    is_owner        BOOLEAN NOT NULL DEFAULT false,  -- bypasses role_permissions: every present and future permission
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT roles_system_no_org CHECK (NOT (is_system AND organization_id IS NOT NULL)),
    CONSTRAINT roles_owner_is_system CHECK (NOT (is_owner AND NOT is_system)),
    UNIQUE (organization_id, scope, name)
);
-- The UNIQUE above doesn't catch collisions between system roles
-- (organization_id NULL isn't comparable); enforced separately:
CREATE UNIQUE INDEX idx_roles_system_name ON roles (scope, name) WHERE organization_id IS NULL;

CREATE TABLE role_permissions (
    role_id       UUID NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_id SMALLINT NOT NULL REFERENCES permissions(id) ON DELETE CASCADE,
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE org_memberships (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id         UUID NOT NULL REFERENCES roles(id),
    invited_by      UUID REFERENCES users(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (organization_id, user_id)
);

-- ---------------------------------------------------------------------
-- Projects, cross-organization collaboration, and memberships
-- ---------------------------------------------------------------------

CREATE TABLE projects (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id   UUID NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    name              TEXT NOT NULL,
    address           JSONB NOT NULL DEFAULT '{}'::jsonb,
    latitude          NUMERIC(10,7),
    longitude         NUMERIC(10,7),
    investment_amount NUMERIC(14,2),
    surface_area      NUMERIC(12,2),
    started_at        DATE,
    finished_at       DATE,
    is_finished       BOOLEAN NOT NULL DEFAULT false,
    created_by        UUID NOT NULL REFERENCES users(id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);

CREATE TABLE project_progress_snapshots (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    recorded_on DATE NOT NULL,
    percent    SMALLINT NOT NULL CHECK (percent BETWEEN 0 AND 100),
    UNIQUE (project_id, recorded_on)
);

-- ADR-0025: ceiling_role_id replaces the fixed access_level enum.
CREATE TABLE project_organizations (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    organization_id   UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    organization_type TEXT NOT NULL DEFAULT 'collaborator'
                        CHECK (organization_type IN ('collaborator','municipality','professional_college')),
    ceiling_role_id   UUID NOT NULL REFERENCES roles(id),
    assigned_by       UUID NOT NULL REFERENCES users(id),
    is_active         BOOLEAN NOT NULL DEFAULT true,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, organization_id)
);

CREATE TABLE project_memberships (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id              UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id                 UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id         UUID NOT NULL REFERENCES organizations(id),
    project_organization_id UUID REFERENCES project_organizations(id) ON DELETE CASCADE,
    role_id                 UUID NOT NULL REFERENCES roles(id),
    is_active               BOOLEAN NOT NULL DEFAULT true,
    disabled_by             UUID REFERENCES users(id),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, user_id)
);

-- ---------------------------------------------------------------------
-- Observations (field notes/photo reports) and binary assets
-- ---------------------------------------------------------------------

CREATE TABLE observations (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    sequence_number INTEGER NOT NULL,
    kind            TEXT NOT NULL DEFAULT 'photo_report' CHECK (kind IN ('photo_report','field_note')),
    comment         TEXT,
    classification  SMALLINT CHECK (classification BETWEEN 1 AND 5),
    latitude        NUMERIC(10,7),
    longitude       NUMERIC(10,7),
    status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
    is_hidden       BOOLEAN NOT NULL DEFAULT false,
    created_by      UUID NOT NULL REFERENCES users(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, sequence_number)
);

-- owner_type/owner_id is polymorphic: Postgres doesn't support polymorphic
-- FKs, so that pair's referential integrity is validated in the backend (Go).
CREATE TABLE media_assets (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_type    TEXT NOT NULL CHECK (owner_type IN ('observation','document','ticket_message')),
    owner_id      UUID NOT NULL,
    storage_key   TEXT NOT NULL,
    mime_type     TEXT NOT NULL,
    size_bytes    BIGINT NOT NULL CHECK (size_bytes >= 0),
    checksum      TEXT,
    latitude      NUMERIC(10,7),
    longitude     NUMERIC(10,7),
    comment       TEXT,
    sequence_number INTEGER,
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','available','orphaned')),
    uploaded_from TEXT NOT NULL DEFAULT 'mobile' CHECK (uploaded_from IN ('mobile','web')),
    created_by    UUID NOT NULL REFERENCES users(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_media_assets_owner ON media_assets (owner_type, owner_id);

-- Normalized against the dump: documents no longer duplicates url/size/mime,
-- it points to a media_asset instead (an improvement over v0.1.3, which
-- repeated those columns).
CREATE TABLE documents (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title          TEXT NOT NULL,
    category       TEXT NOT NULL DEFAULT 'general'
                     CHECK (category IN ('general','legal','technical','administrative','other')),
    media_asset_id UUID NOT NULL REFERENCES media_assets(id),
    created_by     UUID NOT NULL REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------
-- Checklists: templates and filled instances (ADR-0027: row-based versioning)
-- ---------------------------------------------------------------------

CREATE TABLE checklist_templates (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id        UUID REFERENCES organizations(id) ON DELETE CASCADE, -- NULL = plantilla maestra
    root_uuid              UUID NOT NULL,
    parent_id              UUID REFERENCES checklist_templates(id),
    version                INTEGER NOT NULL DEFAULT 1,
    is_current             BOOLEAN NOT NULL DEFAULT true,
    name                   TEXT NOT NULL,
    norm                   TEXT,
    is_master              BOOLEAN NOT NULL DEFAULT false,
    is_premium             BOOLEAN NOT NULL DEFAULT false,
    price_cents            INTEGER,
    stripe_price_id        TEXT,
    stripe_product_id      TEXT,
    commercial_description TEXT,
    valid_from             DATE,
    valid_until            DATE,
    is_archived            BOOLEAN NOT NULL DEFAULT false,
    created_by             UUID NOT NULL REFERENCES users(id),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT checklist_templates_master_no_org CHECK (NOT (is_master AND organization_id IS NOT NULL))
);
CREATE UNIQUE INDEX idx_checklist_templates_current ON checklist_templates (root_uuid) WHERE is_current;

CREATE TABLE checklist_template_items (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    checklist_template_id  UUID NOT NULL REFERENCES checklist_templates(id) ON DELETE CASCADE,
    position               INTEGER NOT NULL,
    concept                TEXT NOT NULL,
    UNIQUE (checklist_template_id, position)
);

CREATE TABLE checklists (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id           UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    checklist_template_id UUID NOT NULL REFERENCES checklist_templates(id), -- fixed version, never "the current one"
    root_uuid            UUID NOT NULL,
    parent_id            UUID REFERENCES checklists(id),
    version              INTEGER NOT NULL DEFAULT 1,
    is_current           BOOLEAN NOT NULL DEFAULT true,
    location             TEXT,
    is_finished          BOOLEAN NOT NULL DEFAULT false,
    is_archived          BOOLEAN NOT NULL DEFAULT false,
    created_by           UUID NOT NULL REFERENCES users(id),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX idx_checklists_current ON checklists (root_uuid) WHERE is_current;

CREATE TABLE checklist_items (
    id                         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    checklist_id               UUID NOT NULL REFERENCES checklists(id) ON DELETE CASCADE,
    checklist_template_item_id UUID REFERENCES checklist_template_items(id),
    concept                    TEXT NOT NULL,
    passes                     BOOLEAN,
    comment                    TEXT
);

-- ---------------------------------------------------------------------
-- Minutes (same versioning pattern as checklists)
-- ---------------------------------------------------------------------

CREATE TABLE minutes (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    root_uuid   UUID NOT NULL,
    parent_id   UUID REFERENCES minutes(id),
    version     INTEGER NOT NULL DEFAULT 1,
    is_current  BOOLEAN NOT NULL DEFAULT true,
    topic       TEXT NOT NULL,
    is_finished BOOLEAN NOT NULL DEFAULT false,
    is_archived BOOLEAN NOT NULL DEFAULT false,
    created_by  UUID NOT NULL REFERENCES users(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX idx_minutes_current ON minutes (root_uuid) WHERE is_current;

CREATE TABLE minute_points (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    minute_id  UUID NOT NULL REFERENCES minutes(id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    point      TEXT NOT NULL,
    conclusion TEXT,
    UNIQUE (minute_id, position)
);

CREATE TABLE minute_participants (
    minute_id       UUID NOT NULL REFERENCES minutes(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id),
    organization_id UUID NOT NULL REFERENCES organizations(id),
    signed          BOOLEAN NOT NULL DEFAULT false,
    signed_at       TIMESTAMPTZ,
    PRIMARY KEY (minute_id, user_id)
);

-- ---------------------------------------------------------------------
-- ADR-0026: plans, subscription (state), and purchases (history)
-- ---------------------------------------------------------------------

CREATE TABLE plans (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug                    TEXT NOT NULL UNIQUE,
    name                    TEXT NOT NULL,
    monthly_price_cents     INTEGER NOT NULL,
    annual_price_cents      INTEGER,
    stripe_monthly_price_id TEXT,
    stripe_annual_price_id  TEXT,
    projects_limit          INTEGER, -- NULL = no limit
    users_limit             INTEGER,
    storage_limit_gb        INTEGER,
    photo_limit             INTEGER,
    is_active               BOOLEAN NOT NULL DEFAULT true,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE plan_features (
    plan_id       UUID NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
    feature_key   TEXT NOT NULL,
    feature_value JSONB NOT NULL,
    PRIMARY KEY (plan_id, feature_key)
);

-- Current state, 1:1 with the organization. Upserted on every Stripe webhook.
CREATE TABLE subscriptions (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id       UUID NOT NULL UNIQUE REFERENCES organizations(id) ON DELETE CASCADE,
    plan_id               UUID NOT NULL REFERENCES plans(id),
    stripe_subscription_id TEXT UNIQUE,
    status                TEXT NOT NULL CHECK (status IN ('trialing','active','past_due','canceled','incomplete')),
    current_period_end     TIMESTAMPTZ,
    cancel_at_period_end   BOOLEAN NOT NULL DEFAULT false,
    trial_ends_at          TIMESTAMPTZ,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Append-only ledger. An existing row is never updated.
CREATE TABLE purchases (
    id                       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id          UUID NOT NULL REFERENCES organizations(id),
    user_id                  UUID NOT NULL REFERENCES users(id),
    subscription_id          UUID REFERENCES subscriptions(id),
    purchasable_type         TEXT NOT NULL CHECK (purchasable_type IN ('subscription_invoice','checklist_template','storage_addon')),
    purchasable_id           UUID,
    stripe_payment_intent_id TEXT,
    stripe_invoice_id        TEXT,
    amount_cents             INTEGER NOT NULL,
    currency                 TEXT NOT NULL DEFAULT 'usd',
    status                   TEXT NOT NULL CHECK (status IN ('succeeded','failed','refunded')),
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE usage_counters (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    asset_type      TEXT NOT NULL CHECK (asset_type IN ('photo_report','storage_gb','project','user')),
    amount          INTEGER NOT NULL,
    used            INTEGER NOT NULL DEFAULT 0,
    purchase_id     UUID REFERENCES purchases(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------
-- ADR-0022: multi-device sessions and push
-- ---------------------------------------------------------------------

CREATE TABLE sessions (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id          TEXT NOT NULL,
    device_name        TEXT,
    platform           TEXT CHECK (platform IN ('ios','android','web')),
    refresh_token_hash TEXT NOT NULL,
    ip_address         INET,
    last_used_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at         TIMESTAMPTZ,
    UNIQUE (user_id, device_id)
);

-- fcm_token is NOT globally unique (v0.1.3's dump had it that way, and
-- that's the bug we found): the upsert key is (user_id, device_id).
CREATE TABLE device_push_tokens (
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id  TEXT NOT NULL,
    fcm_token  TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, device_id)
);

-- ---------------------------------------------------------------------
-- ADR-0003: offline-first sync
-- ---------------------------------------------------------------------

CREATE TABLE sync_sessions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id),
    status          TEXT NOT NULL DEFAULT 'processing'
                      CHECK (status IN ('processing','completed','failed','partial','warning')),
    manifest        JSONB NOT NULL,
    processed_uuids JSONB NOT NULL DEFAULT '[]'::jsonb,
    failed_uuids    JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at    TIMESTAMPTZ
);

-- ---------------------------------------------------------------------
-- Invites, support tickets, audit log, and superadmin
-- (no ADR yet documents the support-tickets decision — see plan.md)
-- ---------------------------------------------------------------------

CREATE TABLE invites (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    email           CITEXT NOT NULL,
    role_id         UUID NOT NULL REFERENCES roles(id),
    project_scopes  JSONB NOT NULL DEFAULT '[]'::jsonb,
    sender_id       UUID NOT NULL REFERENCES users(id),
    token           TEXT NOT NULL UNIQUE,
    expires_at      TIMESTAMPTZ NOT NULL,
    accepted_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE tickets (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    title           TEXT NOT NULL,
    is_closed       BOOLEAN NOT NULL DEFAULT false,
    created_by      UUID NOT NULL REFERENCES users(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE ticket_messages (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    ticket_id  UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    author_id  UUID NOT NULL REFERENCES users(id),
    message    TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE audit_log (
    id              BIGSERIAL PRIMARY KEY,
    organization_id UUID REFERENCES organizations(id),
    actor_id        UUID REFERENCES users(id),
    action          TEXT NOT NULL,
    subject_type    TEXT NOT NULL,
    subject_id      UUID NOT NULL,
    diff            JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_log_subject ON audit_log (subject_type, subject_id);

CREATE TABLE platform_admins (
    user_id       UUID PRIMARY KEY REFERENCES users(id),
    platform_role TEXT NOT NULL DEFAULT 'superadmin',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Idempotency for inbound webhooks (Stripe, etc.) — a pattern already
-- proven in v0.1.3, kept as-is.
CREATE TABLE webhook_events (
    id         BIGSERIAL PRIMARY KEY,
    provider   TEXT NOT NULL,
    event_id   TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, event_id)
);

-- =====================================================================
-- Integrity triggers
-- =====================================================================

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION set_updated_at() RETURNS TRIGGER AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_organizations_updated_at BEFORE UPDATE ON organizations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_users_updated_at BEFORE UPDATE ON users
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_projects_updated_at BEFORE UPDATE ON projects
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_observations_updated_at BEFORE UPDATE ON observations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_tickets_updated_at BEFORE UPDATE ON tickets
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER trg_subscriptions_updated_at BEFORE UPDATE ON subscriptions
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ADR-0025: a role_id must have the correct scope and, if it isn't a
-- system role, belong to the same organization as the row that uses it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION enforce_role_scope() RETURNS TRIGGER AS $$
DECLARE
  v_scope TEXT;
  v_role_org UUID;
BEGIN
  SELECT scope, organization_id INTO v_scope, v_role_org FROM roles WHERE id = NEW.role_id;
  IF v_scope IS NULL THEN
    RAISE EXCEPTION 'role_id % no existe', NEW.role_id;
  END IF;
  IF v_scope <> TG_ARGV[0] THEN
    RAISE EXCEPTION 'el rol % tiene scope %, se esperaba %', NEW.role_id, v_scope, TG_ARGV[0];
  END IF;
  IF v_role_org IS NOT NULL AND v_role_org <> NEW.organization_id THEN
    RAISE EXCEPTION 'el rol % pertenece a otra organización', NEW.role_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_org_memberships_role_scope
  BEFORE INSERT OR UPDATE ON org_memberships
  FOR EACH ROW EXECUTE FUNCTION enforce_role_scope('organization');

CREATE TRIGGER trg_project_memberships_role_scope
  BEFORE INSERT OR UPDATE ON project_memberships
  FOR EACH ROW EXECUTE FUNCTION enforce_role_scope('project');

-- The ceiling of a linked organization must be a project-scoped role,
-- and if it's custom it must belong to the organization that owns the project.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION enforce_ceiling_role_scope() RETURNS TRIGGER AS $$
DECLARE
  v_scope TEXT;
  v_role_org UUID;
  v_owner_org UUID;
BEGIN
  SELECT scope, organization_id INTO v_scope, v_role_org FROM roles WHERE id = NEW.ceiling_role_id;
  SELECT organization_id INTO v_owner_org FROM projects WHERE id = NEW.project_id;
  IF v_scope <> 'project' THEN
    RAISE EXCEPTION 'ceiling_role_id % debe tener scope project', NEW.ceiling_role_id;
  END IF;
  IF v_role_org IS NOT NULL AND v_role_org <> v_owner_org THEN
    RAISE EXCEPTION 'el rol techo % no pertenece a la organización dueña del proyecto', NEW.ceiling_role_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_project_organizations_ceiling_scope
  BEFORE INSERT OR UPDATE ON project_organizations
  FOR EACH ROW EXECUTE FUNCTION enforce_ceiling_role_scope();

-- If the membership's organization_id isn't the organization that owns
-- the project, project_organization_id (the ceiling) is required.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION enforce_project_membership_ceiling() RETURNS TRIGGER AS $$
DECLARE
  v_owner_org UUID;
BEGIN
  SELECT organization_id INTO v_owner_org FROM projects WHERE id = NEW.project_id;
  IF NEW.organization_id <> v_owner_org AND NEW.project_organization_id IS NULL THEN
    RAISE EXCEPTION 'una membresía de proyecto de una organización externa requiere project_organization_id';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_project_memberships_ceiling_required
  BEFORE INSERT OR UPDATE ON project_memberships
  FOR EACH ROW EXECUTE FUNCTION enforce_project_membership_ceiling();

-- =====================================================================
-- Seed: permission catalog and system roles
-- Representative list, not exhaustive — it's filled in as the backend
-- defines its endpoints, but the mechanism itself is fixed.
-- =====================================================================

INSERT INTO permissions (key, scope, description) VALUES
  ('project.create',            'organization', 'Crear proyectos en la organización'),
  ('project.update',             'project',      'Editar datos de un proyecto'),
  ('project.delete',             'project',      'Eliminar (soft-delete) un proyecto'),
  ('member.invite',              'organization', 'Invitar usuarios a la organización'),
  ('member.remove',              'organization', 'Remover usuarios de la organización'),
  ('role.manage',                'organization', 'Crear/editar roles personalizados'),
  ('billing.manage',             'organization', 'Gestionar suscripción y método de pago'),
  ('observation.create',         'project',      'Crear notas/reportes fotográficos'),
  ('observation.delete',         'project',      'Eliminar notas/reportes fotográficos'),
  ('document.upload',            'project',      'Subir documentos (premium)'),
  ('checklist_template.manage',  'organization', 'Crear/editar plantillas de checklist'),
  ('checklist.fill',             'project',      'Diligenciar un checklist'),
  ('minute.create',              'project',      'Crear minutas'),
  ('minute.sign',                'project',      'Firmar una minuta como participante'),
  ('ticket.create',              'organization', 'Crear tickets de soporte'),
  ('ticket.respond',             'organization', 'Responder tickets de soporte')
ON CONFLICT DO NOTHING;

INSERT INTO roles (organization_id, scope, name, is_system, is_owner) VALUES
  (NULL, 'organization', 'owner',  true, true),
  (NULL, 'organization', 'admin',  true, false),
  (NULL, 'organization', 'member', true, false),
  (NULL, 'organization', 'viewer', true, false),
  (NULL, 'project', 'manager',      true, false),
  (NULL, 'project', 'collaborator', true, false),
  (NULL, 'project', 'inspector',    true, false),
  (NULL, 'project', 'observer',     true, false)
ON CONFLICT DO NOTHING;

-- admin: everything except billing.manage and role.manage (reserved for owner)
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'organization' AND r.name = 'admin' AND r.organization_id IS NULL
  AND p.key NOT IN ('billing.manage','role.manage')
ON CONFLICT DO NOTHING;

-- member: can operate on projects but not manage the organization
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'organization' AND r.name = 'member' AND r.organization_id IS NULL
  AND p.key IN ('project.create','observation.create','document.upload',
                'checklist_template.manage','ticket.create','ticket.respond')
ON CONFLICT DO NOTHING;

-- viewer: read-only (no write permissions in the seed catalog)

-- manager (project): full operational control within the project
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'project' AND r.name = 'manager' AND r.organization_id IS NULL
  AND p.scope = 'project'
ON CONFLICT DO NOTHING;

-- collaborator: can create field content, not delete or administer
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'project' AND r.name = 'collaborator' AND r.organization_id IS NULL
  AND p.key IN ('observation.create','document.upload','checklist.fill','minute.create','minute.sign')
ON CONFLICT DO NOTHING;

-- inspector (linked external organization): can inspect and sign
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.scope = 'project' AND r.name = 'inspector' AND r.organization_id IS NULL
  AND p.key IN ('observation.create','checklist.fill','minute.sign')
ON CONFLICT DO NOTHING;

-- observer (linked external organization): read-only (no write
-- permissions in the seed catalog)

-- =====================================================================
-- Deliberately out of scope in this file (see the ADR docs):
--  * Row-Level Security (RLS) by organization_id — defined together with
--    the Go backend's auth middleware, not here, to settle first how
--    app.current_org_id gets set per request.
--  * Partitioning media_assets/audit_log by date — only if real volume
--    justifies it (see open questions: validate real volume).
--  * Backup/RPO-RTO policy — an explicit open question (see platform-docs).
-- =====================================================================

-- +goose Down

DROP TABLE IF EXISTS webhook_events CASCADE;
DROP TABLE IF EXISTS platform_admins CASCADE;
DROP TABLE IF EXISTS audit_log CASCADE;
DROP TABLE IF EXISTS ticket_messages CASCADE;
DROP TABLE IF EXISTS tickets CASCADE;
DROP TABLE IF EXISTS invites CASCADE;
DROP TABLE IF EXISTS sync_sessions CASCADE;
DROP TABLE IF EXISTS device_push_tokens CASCADE;
DROP TABLE IF EXISTS sessions CASCADE;
DROP TABLE IF EXISTS usage_counters CASCADE;
DROP TABLE IF EXISTS purchases CASCADE;
DROP TABLE IF EXISTS subscriptions CASCADE;
DROP TABLE IF EXISTS plan_features CASCADE;
DROP TABLE IF EXISTS plans CASCADE;
DROP TABLE IF EXISTS minute_participants CASCADE;
DROP TABLE IF EXISTS minute_points CASCADE;
DROP TABLE IF EXISTS minutes CASCADE;
DROP TABLE IF EXISTS checklist_items CASCADE;
DROP TABLE IF EXISTS checklists CASCADE;
DROP TABLE IF EXISTS checklist_template_items CASCADE;
DROP TABLE IF EXISTS checklist_templates CASCADE;
DROP TABLE IF EXISTS documents CASCADE;
DROP TABLE IF EXISTS media_assets CASCADE;
DROP TABLE IF EXISTS observations CASCADE;
DROP TABLE IF EXISTS project_memberships CASCADE;
DROP TABLE IF EXISTS project_organizations CASCADE;
DROP TABLE IF EXISTS project_progress_snapshots CASCADE;
DROP TABLE IF EXISTS projects CASCADE;
DROP TABLE IF EXISTS org_memberships CASCADE;
DROP TABLE IF EXISTS role_permissions CASCADE;
DROP TABLE IF EXISTS roles CASCADE;
DROP TABLE IF EXISTS permissions CASCADE;
DROP TABLE IF EXISTS users CASCADE;
DROP TABLE IF EXISTS organizations CASCADE;

DROP FUNCTION IF EXISTS enforce_project_membership_ceiling();
DROP FUNCTION IF EXISTS enforce_ceiling_role_scope();
DROP FUNCTION IF EXISTS enforce_role_scope();
DROP FUNCTION IF EXISTS set_updated_at();
