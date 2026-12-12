package billing

import "errors"

var (
	ErrPlanNotFound         = errors.New("plan not found")
	ErrSubscriptionNotFound = errors.New("subscription not found")

	ErrNotAnOrgMember   = errors.New("user is not a member of this organization")
	ErrPermissionDenied = errors.New("permission denied")

	ErrCheckoutLinkNotFound    = errors.New("checkout link not found")
	ErrCheckoutLinkExpired     = errors.New("checkout link has expired")
	ErrCheckoutLinkAlreadyUsed = errors.New("checkout link has already been used")

	// ErrWebhookSignatureInvalid means the Stripe-Signature header didn't
	// verify against STRIPE_WEBHOOK_SECRET — the request is rejected
	// outright, before any event is parsed.
	ErrWebhookSignatureInvalid = errors.New("invalid webhook signature")

	// ErrDuplicateWebhookEvent means webhook_events already has this
	// (provider, event_id) — Stripe's own retry/idempotency guarantee,
	// not an error to the caller: the handler treats it as "already
	// processed, nothing to do."
	ErrDuplicateWebhookEvent = errors.New("webhook event already processed")

	// ErrUnmappedStripeSubscription means a customer.subscription.*
	// webhook named a Stripe subscription id this backend has no row
	// for yet — it should have been created by an earlier
	// checkout.session.completed event; this is a data integrity
	// problem, not a normal case, so it's surfaced rather than silently
	// ignored.
	ErrUnmappedStripeSubscription = errors.New("no subscription row for this Stripe subscription id")
)
