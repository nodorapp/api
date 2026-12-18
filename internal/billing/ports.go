package billing

import "context"

// OrgPermissionChecker gates checkout-link creation ('billing.manage').
// Implemented by rbac.Service.
type OrgPermissionChecker interface {
	CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error)
}

// OrgMembershipChecker is the read gate for viewing an organization's
// subscription. Implemented by organizations.Service.
type OrgMembershipChecker interface {
	IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error)
}

// OwnerLookup finds an organization's owner. purchases.user_id is
// NOT NULL, but a recurring invoice.paid webhook carries no acting
// user — the organization's owner is attributed instead, the same
// person ADR-0021 already treats as responsible for its billing.
// Implemented by organizations.Service.
type OwnerLookup interface {
	FindOwnerUserID(ctx context.Context, organizationID string) (string, error)
}

// UserEmailLookup resolves a user id to its email, for a purchase
// receipt email (ADR-0012) — the webhook handler only ever has a user
// id (metadata's "user_id", or OwnerLookup's result for a recurring
// charge with no acting user), never an email directly. Implemented by
// organizations.Service.
type UserEmailLookup interface {
	FindUserEmail(ctx context.Context, userID string) (string, error)
}

// EmailSender sends a purchase receipt email (ADR-0012). Implemented
// directly by internal/platform/email.Client.
type EmailSender interface {
	Send(ctx context.Context, to, subject, htmlBody, textBody string) error
}

// WebhookVerifier checks a Stripe webhook request's signature and, once
// verified, hands back the event's id, type, and raw object JSON — the
// service decodes that JSON itself into the tiny shape it needs per
// event type, so nothing outside this port and its adapter
// (internal/billing/stripeclient) depends on the Stripe SDK's own types.
type WebhookVerifier interface {
	VerifyAndParse(payload []byte, signatureHeader string) (eventID, eventType string, dataJSON []byte, err error)
}

// CheckoutSessionCreator creates a real Stripe Checkout Session and
// returns its hosted URL. Implemented by internal/billing/stripeclient.
type CheckoutSessionCreator interface {
	CreateCheckoutSession(ctx context.Context, params CheckoutSessionParams) (checkoutURL string, err error)
}

// CheckoutSessionParams is this module's own vocabulary for a checkout
// request, translated into the Stripe SDK's params only inside the
// stripeclient adapter.
type CheckoutSessionParams struct {
	Mode                  string // "subscription" or "payment"
	StripePriceID         string
	Quantity              int64
	SuccessURL, CancelURL string
	Metadata              map[string]string
}

// Repository persists plans, plan features, subscriptions, purchases,
// usage counters, and checkout links. Implemented by
// internal/billing/postgres.
type Repository interface {
	ListActivePlans(ctx context.Context) ([]Plan, error)
	FindPlanByID(ctx context.Context, planID string) (Plan, error)
	// FindPlanBySlug resolves a plan by its well-known slug (e.g. "free")
	// so callers don't hardcode a plan UUID — same idiom as
	// organizations.Repository.FindSystemRoleID.
	FindPlanBySlug(ctx context.Context, slug string) (Plan, error)
	FindPlanFeature(ctx context.Context, planID, featureKey string) (PlanFeature, error)

	FindSubscriptionByOrganization(ctx context.Context, organizationID string) (Subscription, error)
	FindSubscriptionByStripeID(ctx context.Context, stripeSubscriptionID string) (Subscription, error)
	// UpsertSubscription inserts or updates the organization's one
	// subscription row (UNIQUE organization_id, ADR-0026), and, if its
	// plan changed, upserts that plan's baseline usage_counters rows
	// (PurchaseID nil) to match the new plan's limit columns — leaving
	// any existing Used alone, and any add-on rows (PurchaseID set)
	// untouched.
	UpsertSubscription(ctx context.Context, s Subscription) (Subscription, error)

	CreatePurchase(ctx context.Context, p Purchase) (Purchase, error)
	// GrantUsageAddon records a purchased add-on as its own
	// usage_counters row (PurchaseID set), on top of whatever the
	// organization's plan already grants.
	GrantUsageAddon(ctx context.Context, organizationID, assetType string, amount int, purchaseID string) error

	// SumUsageCounters returns every usage_counters row's Amount and
	// Used, summed, for (organizationID, assetType).
	SumUsageCounters(ctx context.Context, organizationID, assetType string) (totalAmount, totalUsed int, err error)
	// IncrementUsage distributes delta across the organization's
	// usage_counters rows for assetType, oldest grant first, each up to
	// its own Amount — see billing.Service.IncrementUsage.
	IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error

	// HasSucceededPurchase reports whether organizationID holds a
	// 'succeeded' purchase for this specific purchasable.
	HasSucceededPurchase(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error)

	// IsWebhookEventNew records (provider, eventID) in webhook_events
	// and reports whether it was new — false means this event was
	// already processed (ADR-0026's own idempotency requirement).
	IsWebhookEventNew(ctx context.Context, provider, eventID string) (bool, error)

	CreateCheckoutLink(ctx context.Context, link CheckoutLink) (CheckoutLink, error)
	FindCheckoutLinkByTokenHash(ctx context.Context, tokenHash string) (CheckoutLink, error)
	MarkCheckoutLinkUsed(ctx context.Context, linkID string) error
}
