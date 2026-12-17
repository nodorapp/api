// Package postgres is the Postgres adapter for the billing module
// (ADR-0016): it implements billing.Repository against the plans,
// plan_features, subscriptions, purchases, usage_counters,
// webhook_events, and checkout_links tables, and contains no business
// logic of its own.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nodorapp/api/internal/billing"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const planColumns = `
	id::text, slug, name, monthly_price_cents, annual_price_cents,
	coalesce(stripe_monthly_price_id, ''), coalesce(stripe_annual_price_id, ''),
	projects_limit, users_limit, storage_limit_gb, photo_limit, is_active, created_at
`

func scanPlan(row pgx.Row) (billing.Plan, error) {
	var p billing.Plan
	err := row.Scan(&p.ID, &p.Slug, &p.Name, &p.MonthlyPriceCents, &p.AnnualPriceCents,
		&p.StripeMonthlyPriceID, &p.StripeAnnualPriceID,
		&p.ProjectsLimit, &p.UsersLimit, &p.StorageLimitGB, &p.PhotoLimit, &p.IsActive, &p.CreatedAt)
	return p, err
}

func (r *Repository) ListActivePlans(ctx context.Context) ([]billing.Plan, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+planColumns+` FROM plans WHERE is_active = true ORDER BY monthly_price_cents`)
	if err != nil {
		return nil, fmt.Errorf("listing plans: %w", err)
	}
	defer rows.Close()

	var plans []billing.Plan
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning plan: %w", err)
		}
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

func (r *Repository) FindPlanByID(ctx context.Context, planID string) (billing.Plan, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+planColumns+` FROM plans WHERE id = $1::uuid`, planID)
	p, err := scanPlan(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.Plan{}, billing.ErrPlanNotFound
		}
		return billing.Plan{}, fmt.Errorf("finding plan: %w", err)
	}
	return p, nil
}

func (r *Repository) FindPlanBySlug(ctx context.Context, slug string) (billing.Plan, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+planColumns+` FROM plans WHERE slug = $1`, slug)
	p, err := scanPlan(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.Plan{}, billing.ErrPlanNotFound
		}
		return billing.Plan{}, fmt.Errorf("finding plan by slug: %w", err)
	}
	return p, nil
}

func (r *Repository) FindPlanFeature(ctx context.Context, planID, featureKey string) (billing.PlanFeature, error) {
	var f billing.PlanFeature
	err := r.pool.QueryRow(ctx, `
		SELECT plan_id::text, feature_key, feature_value FROM plan_features
		WHERE plan_id = $1::uuid AND feature_key = $2
	`, planID, featureKey).Scan(&f.PlanID, &f.FeatureKey, &f.FeatureValue)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.PlanFeature{}, billing.ErrPlanNotFound
		}
		return billing.PlanFeature{}, fmt.Errorf("finding plan feature: %w", err)
	}
	return f, nil
}

const subscriptionColumns = `
	id::text, organization_id::text, plan_id::text, coalesce(stripe_subscription_id, ''),
	status, current_period_end, cancel_at_period_end, trial_ends_at, created_at, updated_at
`

func scanSubscription(row pgx.Row) (billing.Subscription, error) {
	var s billing.Subscription
	err := row.Scan(&s.ID, &s.OrganizationID, &s.PlanID, &s.StripeSubscriptionID,
		&s.Status, &s.CurrentPeriodEnd, &s.CancelAtPeriodEnd, &s.TrialEndsAt, &s.CreatedAt, &s.UpdatedAt)
	return s, err
}

func (r *Repository) FindSubscriptionByOrganization(ctx context.Context, organizationID string) (billing.Subscription, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+subscriptionColumns+` FROM subscriptions WHERE organization_id = $1::uuid`, organizationID)
	s, err := scanSubscription(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.Subscription{}, billing.ErrSubscriptionNotFound
		}
		return billing.Subscription{}, fmt.Errorf("finding subscription: %w", err)
	}
	return s, nil
}

func (r *Repository) FindSubscriptionByStripeID(ctx context.Context, stripeSubscriptionID string) (billing.Subscription, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+subscriptionColumns+` FROM subscriptions WHERE stripe_subscription_id = $1`, stripeSubscriptionID)
	s, err := scanSubscription(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.Subscription{}, billing.ErrSubscriptionNotFound
		}
		return billing.Subscription{}, fmt.Errorf("finding subscription by Stripe id: %w", err)
	}
	return s, nil
}

// assetTypeForLimitColumn pairs each usage_counters.asset_type with the
// plans column that grants its baseline — see billing.Service's own
// comment on CheckEntitlement for why they match the CHECK constraint
// one-for-one.
var assetTypeLimitColumn = map[string]string{
	billing.AssetTypeProject:     "projects_limit",
	billing.AssetTypeUser:        "users_limit",
	billing.AssetTypeStorageGB:   "storage_limit_gb",
	billing.AssetTypePhotoReport: "photo_limit",
}

// UpsertSubscription inserts or updates the organization's one
// subscription row and, when the plan changed (or the row is new),
// (re)seeds that plan's baseline usage_counters rows (PurchaseID nil)
// to the new plan's limit columns, leaving Used and any add-on rows
// untouched.
func (r *Repository) UpsertSubscription(ctx context.Context, s billing.Subscription) (billing.Subscription, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return billing.Subscription{}, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var previousPlanID string
	_ = tx.QueryRow(ctx, `SELECT plan_id::text FROM subscriptions WHERE organization_id = $1::uuid`, s.OrganizationID).Scan(&previousPlanID)

	row := tx.QueryRow(ctx, `
		INSERT INTO subscriptions (organization_id, plan_id, stripe_subscription_id, status, current_period_end, cancel_at_period_end, trial_ends_at)
		VALUES ($1::uuid, $2::uuid, nullif($3, ''), $4, $5, $6, $7)
		ON CONFLICT (organization_id) DO UPDATE SET
			plan_id = excluded.plan_id,
			stripe_subscription_id = coalesce(excluded.stripe_subscription_id, subscriptions.stripe_subscription_id),
			status = excluded.status,
			current_period_end = excluded.current_period_end,
			cancel_at_period_end = excluded.cancel_at_period_end,
			trial_ends_at = excluded.trial_ends_at,
			updated_at = now()
		RETURNING `+subscriptionColumns+`
	`, s.OrganizationID, s.PlanID, s.StripeSubscriptionID, s.Status, s.CurrentPeriodEnd, s.CancelAtPeriodEnd, s.TrialEndsAt)
	updated, err := scanSubscription(row)
	if err != nil {
		return billing.Subscription{}, fmt.Errorf("upserting subscription: %w", err)
	}

	if previousPlanID != updated.PlanID {
		plan, err := r.FindPlanByID(ctx, updated.PlanID)
		if err != nil {
			return billing.Subscription{}, err
		}
		for assetType, column := range assetTypeLimitColumn {
			limit := planLimitValue(plan, assetType)
			if limit == nil {
				continue // unlimited: no baseline counter needed
			}
			amount := usageCounterAmount(assetType, *limit)
			// There's no unique index to upsert against (usage_counters
			// intentionally allows several grant rows per org+asset_type —
			// see billing.Repository's own comment), so the single
			// baseline row (purchase_id IS NULL) is found explicitly: a
			// plan change updates its amount in place, leaving Used
			// exactly as it was; a brand new subscription has no such
			// row yet, so one is inserted.
			var existingID string
			err := tx.QueryRow(ctx, `
				SELECT id::text FROM usage_counters
				WHERE organization_id = $1::uuid AND asset_type = $2 AND purchase_id IS NULL
			`, updated.OrganizationID, assetType).Scan(&existingID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return billing.Subscription{}, fmt.Errorf("finding baseline usage counter %s: %w", column, err)
			}
			if existingID != "" {
				_, err = tx.Exec(ctx, `UPDATE usage_counters SET amount = $2 WHERE id = $1::uuid`, existingID, amount)
			} else {
				_, err = tx.Exec(ctx, `
					INSERT INTO usage_counters (organization_id, asset_type, amount, purchase_id)
					VALUES ($1::uuid, $2, $3, NULL)
				`, updated.OrganizationID, assetType, amount)
			}
			if err != nil {
				return billing.Subscription{}, fmt.Errorf("upserting usage counter %s: %w", column, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return billing.Subscription{}, fmt.Errorf("committing subscription upsert: %w", err)
	}
	return updated, nil
}

// bytesPerGB converts a plan's storage_limit_gb (whole gigabytes) into the
// unit usage_counters.amount/used actually track for AssetTypeStorageGB.
// A per-photo increment is typically a few MB — tracking in whole GB would
// round every single increment down to 0 and the counter would never
// move — so storage is the one asset type tracked in raw bytes
// internally; converting back to GB for display is left to whatever
// later reads it (nothing does yet — see ADR note in the increment
// call site), the same way amount's unit for every other asset type is
// "whichever unit that asset type's plan column is already in".
const bytesPerGB = 1 << 30

// usageCounterAmount converts a plan's raw limit value into the unit
// usage_counters.amount stores for assetType — see bytesPerGB.
func usageCounterAmount(assetType string, limit int) int {
	if assetType == billing.AssetTypeStorageGB {
		return limit * bytesPerGB
	}
	return limit
}

func planLimitValue(p billing.Plan, assetType string) *int {
	switch assetType {
	case billing.AssetTypeProject:
		return p.ProjectsLimit
	case billing.AssetTypeUser:
		return p.UsersLimit
	case billing.AssetTypeStorageGB:
		return p.StorageLimitGB
	case billing.AssetTypePhotoReport:
		return p.PhotoLimit
	default:
		return nil
	}
}

func (r *Repository) CreatePurchase(ctx context.Context, p billing.Purchase) (billing.Purchase, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO purchases (organization_id, user_id, subscription_id, purchasable_type, purchasable_id,
			stripe_payment_intent_id, stripe_invoice_id, amount_cents, currency, status)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::uuid, nullif($6, ''), nullif($7, ''), $8, $9, $10)
		RETURNING id::text
	`, p.OrganizationID, p.UserID, p.SubscriptionID, p.PurchasableType, p.PurchasableID,
		p.StripePaymentIntentID, p.StripeInvoiceID, p.AmountCents, p.Currency, p.Status).Scan(&id)
	if err != nil {
		return billing.Purchase{}, fmt.Errorf("creating purchase: %w", err)
	}
	p.ID = id
	return p, nil
}

func (r *Repository) GrantUsageAddon(ctx context.Context, organizationID, assetType string, amount int, purchaseID string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO usage_counters (organization_id, asset_type, amount, purchase_id)
		VALUES ($1::uuid, $2, $3, $4::uuid)
	`, organizationID, assetType, amount, purchaseID)
	if err != nil {
		return fmt.Errorf("granting usage add-on: %w", err)
	}
	return nil
}

func (r *Repository) SumUsageCounters(ctx context.Context, organizationID, assetType string) (totalAmount, totalUsed int, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT coalesce(sum(amount), 0), coalesce(sum(used), 0)
		FROM usage_counters WHERE organization_id = $1::uuid AND asset_type = $2
	`, organizationID, assetType).Scan(&totalAmount, &totalUsed)
	if err != nil {
		return 0, 0, fmt.Errorf("summing usage counters: %w", err)
	}
	return totalAmount, totalUsed, nil
}

// IncrementUsage distributes delta across the organization's
// usage_counters rows for assetType — growing usage (delta > 0) fills
// each grant's remaining room oldest-first, shrinking it (delta < 0, an
// item deleted/removed) drains whichever grants actually have used > 0,
// since a specific unit of usage was never tagged to the one grant that
// absorbed it. Locks the rows for the duration of the transaction so a
// concurrent call never double-books or double-frees the same capacity.
func (r *Repository) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id::text, amount, used FROM usage_counters
		WHERE organization_id = $1::uuid AND asset_type = $2
		ORDER BY created_at
		FOR UPDATE
	`, organizationID, assetType)
	if err != nil {
		return fmt.Errorf("locking usage counters: %w", err)
	}
	type counter struct {
		id           string
		amount, used int
	}
	var counters []counter
	for rows.Next() {
		var c counter
		if err := rows.Scan(&c.id, &c.amount, &c.used); err != nil {
			rows.Close()
			return fmt.Errorf("scanning usage counter: %w", err)
		}
		counters = append(counters, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	if delta < 0 {
		remaining := -delta
		for _, c := range counters {
			if remaining <= 0 {
				break
			}
			take := c.used
			if take > remaining {
				take = remaining
			}
			if take <= 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE usage_counters SET used = used - $2 WHERE id = $1::uuid`, c.id, take); err != nil {
				return fmt.Errorf("decrementing usage counter: %w", err)
			}
			remaining -= take
		}
		// remaining > 0 here means more was asked freed than any grant
		// shows used — a caller decrementing something it never
		// incremented. Nothing left to safely free; not an error, since
		// tracking stays best-effort (see projects.UsageTracker).
		return tx.Commit(ctx)
	}

	remaining := delta
	for _, c := range counters {
		if remaining <= 0 {
			break
		}
		room := c.amount - c.used
		if room <= 0 {
			continue
		}
		take := room
		if take > remaining {
			take = remaining
		}
		if _, err := tx.Exec(ctx, `UPDATE usage_counters SET used = used + $2 WHERE id = $1::uuid`, c.id, take); err != nil {
			return fmt.Errorf("incrementing usage counter: %w", err)
		}
		remaining -= take
	}
	if remaining > 0 && len(counters) > 0 {
		// Every grant is exhausted (a race past CheckEntitlement, most
		// likely) — record the overage honestly against the most recent
		// grant rather than silently dropping it.
		last := counters[len(counters)-1]
		if _, err := tx.Exec(ctx, `UPDATE usage_counters SET used = used + $2 WHERE id = $1::uuid`, last.id, remaining); err != nil {
			return fmt.Errorf("incrementing usage counter past capacity: %w", err)
		}
	}

	return tx.Commit(ctx)
}

func (r *Repository) HasSucceededPurchase(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM purchases
			WHERE organization_id = $1::uuid AND purchasable_type = $2 AND purchasable_id = $3::uuid AND status = 'succeeded'
		)
	`, organizationID, purchasableType, purchasableID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checking purchase: %w", err)
	}
	return exists, nil
}

func (r *Repository) IsWebhookEventNew(ctx context.Context, provider, eventID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO webhook_events (provider, event_id) VALUES ($1, $2)
		ON CONFLICT (provider, event_id) DO NOTHING
	`, provider, eventID)
	if err != nil {
		return false, fmt.Errorf("recording webhook event: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

const checkoutLinkColumns = `
	id::text, organization_id::text, user_id::text, plan_id::text, billing_cycle, token_hash, expires_at, used_at, created_at
`

func scanCheckoutLink(row pgx.Row) (billing.CheckoutLink, error) {
	var l billing.CheckoutLink
	err := row.Scan(&l.ID, &l.OrganizationID, &l.UserID, &l.PlanID, &l.BillingCycle, &l.TokenHash, &l.ExpiresAt, &l.UsedAt, &l.CreatedAt)
	return l, err
}

func (r *Repository) CreateCheckoutLink(ctx context.Context, link billing.CheckoutLink) (billing.CheckoutLink, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO checkout_links (organization_id, user_id, plan_id, billing_cycle, token_hash, expires_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6)
		RETURNING `+checkoutLinkColumns+`
	`, link.OrganizationID, link.UserID, link.PlanID, link.BillingCycle, link.TokenHash, link.ExpiresAt)
	created, err := scanCheckoutLink(row)
	if err != nil {
		return billing.CheckoutLink{}, fmt.Errorf("creating checkout link: %w", err)
	}
	return created, nil
}

func (r *Repository) FindCheckoutLinkByTokenHash(ctx context.Context, tokenHash string) (billing.CheckoutLink, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+checkoutLinkColumns+` FROM checkout_links WHERE token_hash = $1`, tokenHash)
	link, err := scanCheckoutLink(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return billing.CheckoutLink{}, billing.ErrCheckoutLinkNotFound
		}
		return billing.CheckoutLink{}, fmt.Errorf("finding checkout link: %w", err)
	}
	return link, nil
}

func (r *Repository) MarkCheckoutLinkUsed(ctx context.Context, linkID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE checkout_links SET used_at = now() WHERE id = $1::uuid`, linkID)
	if err != nil {
		return fmt.Errorf("marking checkout link used: %w", err)
	}
	return nil
}
