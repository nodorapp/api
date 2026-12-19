-- +goose Up

-- Replaces 00004's placeholder MVP numbers with the first real catalog,
-- priced deliberately below the per-seat competitors in this space
-- (Fieldwire, Raken, SafetyCulture all charge $19-100+ per user per
-- month) — Nodora prices per organization instead, which only holds up
-- if Pro isn't *also* unlimited-seat at the same flat price, so Pro
-- gets a concrete users_limit here rather than staying NULL. Still no
-- real usage statistics behind these figures; expect them to move once
-- real signups exist, the same way 00004 expected its own replacement.
UPDATE plans SET
  monthly_price_cents = 1900,
  annual_price_cents  = 19000,
  users_limit         = 10,
  photo_limit         = 2000
WHERE slug = 'pro';

-- The tier Pro's flat per-org pricing can't serve: once an organization
-- outgrows 10 users, per-seat competitors would already be charging it
-- hundreds of dollars a month, so there's real room above Pro before
-- Nodora looks underpriced for a large team.
INSERT INTO plans (slug, name, monthly_price_cents, annual_price_cents, projects_limit, users_limit, storage_limit_gb, photo_limit) VALUES
  ('business', 'Business', 7900, 79000, NULL, NULL, 250, NULL)
ON CONFLICT (slug) DO NOTHING;

-- +goose Down

DELETE FROM plans WHERE slug = 'business';

UPDATE plans SET
  monthly_price_cents = 4900,
  annual_price_cents  = 49900,
  users_limit         = NULL,
  photo_limit         = NULL
WHERE slug = 'pro';
