package billing

import (
	"encoding/json"
	"time"
)

// Asset types, matching usage_counters.asset_type's CHECK constraint —
// deliberately the same four kinds a plan's own limit columns cover
// (projects_limit, users_limit, storage_limit_gb, photo_limit).
const (
	AssetTypeProject     = "project"
	AssetTypeUser        = "user"
	AssetTypeStorageGB   = "storage_gb"
	AssetTypePhotoReport = "photo_report"
)

// Subscription statuses, matching subscriptions.status's CHECK constraint.
const (
	SubscriptionStatusTrialing   = "trialing"
	SubscriptionStatusActive     = "active"
	SubscriptionStatusPastDue    = "past_due"
	SubscriptionStatusCanceled   = "canceled"
	SubscriptionStatusIncomplete = "incomplete"
)

// Purchasable types, matching purchases.purchasable_type's CHECK constraint.
const (
	PurchasableSubscriptionInvoice = "subscription_invoice"
	PurchasableChecklistTemplate   = "checklist_template"
	PurchasableStorageAddon        = "storage_addon"
)

// Purchase statuses, matching purchases.status's CHECK constraint.
const (
	PurchaseStatusSucceeded = "succeeded"
	PurchaseStatusFailed    = "failed"
	PurchaseStatusRefunded  = "refunded"
)

type Plan struct {
	ID                   string
	Slug                 string
	Name                 string
	MonthlyPriceCents    int
	AnnualPriceCents     *int
	StripeMonthlyPriceID string
	StripeAnnualPriceID  string
	ProjectsLimit        *int // nil = unlimited
	UsersLimit           *int
	StorageLimitGB       *int
	PhotoLimit           *int
	IsActive             bool
	CreatedAt            time.Time
}

type PlanFeature struct {
	PlanID       string
	FeatureKey   string
	FeatureValue json.RawMessage
}

// Subscription is an organization's current billing state (ADR-0026):
// one row per organization, upserted on every Stripe webhook, never
// appended to as history.
type Subscription struct {
	ID                   string
	OrganizationID       string
	PlanID               string
	StripeSubscriptionID string
	Status               string
	CurrentPeriodEnd     *time.Time
	CancelAtPeriodEnd    bool
	TrialEndsAt          *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// Purchase is one append-only row in the billing ledger (ADR-0026) — a
// subscription charge, or a one-off purchase such as a premium
// checklist template or a storage add-on.
type Purchase struct {
	ID                    string
	OrganizationID        string
	UserID                string
	SubscriptionID        *string
	PurchasableType       string
	PurchasableID         *string
	StripePaymentIntentID string
	StripeInvoiceID       string
	AmountCents           int
	Currency              string
	Status                string
	CreatedAt             time.Time
}

// UsageCounter is one grant of capacity for an asset type: either the
// organization's current plan's baseline (PurchaseID nil) or a specific
// add-on purchase's allocation (PurchaseID set). An asset type's
// effective limit is the sum of every counter's Amount; its usage is the
// sum of every counter's Used.
type UsageCounter struct {
	ID             string
	OrganizationID string
	AssetType      string
	Amount         int
	Used           int
	PurchaseID     *string
	CreatedAt      time.Time
}

// Entitlement is the answer to "can this organization still do X."
// Limit nil means unlimited.
type Entitlement struct {
	AssetType string
	Limit     *int
	Used      int
	Allowed   bool
}

// CheckoutLink is ADR-0021's signed, single-use link: created with a
// random token the caller gets once, and only its hash is kept here.
type CheckoutLink struct {
	ID             string
	OrganizationID string
	UserID         string
	PlanID         string
	BillingCycle   string // "monthly" or "annual"
	TokenHash      string
	ExpiresAt      time.Time
	UsedAt         *time.Time
	CreatedAt      time.Time
}
