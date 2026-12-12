-- +goose Up

-- Seed a baseline plan catalog (ADR-0026, ADR-0010). No ADR or plan.md
-- entry sets real prices or limits — these are placeholder MVP numbers,
-- expected to be replaced with the real catalog before launch, the same
-- way the permission catalog is "filled in" over time rather than fixed
-- up front.
INSERT INTO plans (slug, name, monthly_price_cents, annual_price_cents, projects_limit, users_limit, storage_limit_gb, photo_limit) VALUES
  ('free', 'Free', 0, NULL, 1, 3, 1, 50),
  ('pro',  'Pro',  4900, 49900, NULL, NULL, 50, NULL)
ON CONFLICT (slug) DO NOTHING;

-- checkout_links backs ADR-0021's "signed, single-use link": no ADR or
-- the original schema dump defines its storage, so this follows the
-- same pattern invites and sessions already use for a single-use
-- credential — a random token handed to the client, only its SHA-256
-- hash stored here, consumed once (used_at set) and checked against
-- expires_at.
CREATE TABLE checkout_links (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id),
    plan_id         UUID NOT NULL REFERENCES plans(id),
    billing_cycle   TEXT NOT NULL CHECK (billing_cycle IN ('monthly', 'annual')),
    token_hash      TEXT NOT NULL UNIQUE,
    expires_at      TIMESTAMPTZ NOT NULL,
    used_at         TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE IF EXISTS checkout_links CASCADE;
DELETE FROM plans WHERE slug IN ('free', 'pro');
