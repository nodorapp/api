-- +goose Up

-- Pro and Business are now registered in Stripe (00011's catalog); Free
-- stays NULL on both columns since a $0 plan has no Stripe price behind
-- it to reference.
UPDATE plans SET
  stripe_monthly_price_id = 'price_1UoH518gtvF1bglj3rK4ECWa',
  stripe_annual_price_id  = 'price_1UoH518gtvF1bgljt3z0OMOm'
WHERE slug = 'pro';

UPDATE plans SET
  stripe_monthly_price_id = 'price_1UoH738gtvF1bglj00J0bS5L',
  stripe_annual_price_id  = 'price_1UoH7h8gtvF1bgljk5M3t2a5'
WHERE slug = 'business';

-- +goose Down

UPDATE plans SET stripe_monthly_price_id = NULL, stripe_annual_price_id = NULL
WHERE slug IN ('pro', 'business');
