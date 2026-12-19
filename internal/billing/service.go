package billing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// checkoutLinkTTL is how long a signed checkout link stays redeemable.
// No ADR sets this; 15 minutes matches the project's other short-lived
// link default (internal/platform/storage's presign TTL) and fits
// ADR-0021's "open it right away in Custom Tabs" usage.
const checkoutLinkTTL = 15 * time.Minute

// Service is the billing module's domain core (ADR-0016): plans,
// subscriptions (current state) and purchases (history) per ADR-0026,
// the usage/entitlements engine (ADR-0010), ADR-0021's mobile-to-web
// checkout link, and the Stripe webhook handler. It depends only on
// Repository and the checking/external ports, never on a concrete
// adapter.
type Service struct {
	repo            Repository
	orgPerms        OrgPermissionChecker
	orgMembers      OrgMembershipChecker
	ownerLookup     OwnerLookup
	userEmail       UserEmailLookup
	email           EmailSender
	webhookVerifier WebhookVerifier
	checkoutCreator CheckoutSessionCreator
	apiBaseURL      string
	webBaseURL      string
}

func NewService(repo Repository, orgPerms OrgPermissionChecker, orgMembers OrgMembershipChecker, ownerLookup OwnerLookup, userEmail UserEmailLookup, email EmailSender, webhookVerifier WebhookVerifier, checkoutCreator CheckoutSessionCreator, apiBaseURL, webBaseURL string) *Service {
	return &Service{
		repo: repo, orgPerms: orgPerms, orgMembers: orgMembers, ownerLookup: ownerLookup,
		userEmail: userEmail, email: email,
		webhookVerifier: webhookVerifier, checkoutCreator: checkoutCreator,
		apiBaseURL: apiBaseURL, webBaseURL: webBaseURL,
	}
}

// ListPlans is public pricing information — no gate.
func (s *Service) ListPlans(ctx context.Context) ([]Plan, error) {
	return s.repo.ListActivePlans(ctx)
}

// freePlanSlug is the plan every organization starts on (seeded by
// migration 00004) until its owner upgrades via Stripe Checkout.
const freePlanSlug = "free"

// SeedFreeSubscription gives organizationID a subscription to the
// platform's free plan — called right after an organization is created
// (organizations.Service.ProvisionDefaultOrganization, on a user's first
// login) so CheckEntitlement never sees an organization with zero
// subscription rows (previously only Stripe checkout completion ever
// created one, leaving every other organization permanently unable to
// pass an entitlement check). Goes through UpsertSubscription, not a bare
// insert, so the plan's usage_counters baseline gets seeded the same way
// any other plan change does.
func (s *Service) SeedFreeSubscription(ctx context.Context, organizationID string) error {
	plan, err := s.repo.FindPlanBySlug(ctx, freePlanSlug)
	if err != nil {
		return fmt.Errorf("finding free plan: %w", err)
	}
	_, err = s.repo.UpsertSubscription(ctx, Subscription{
		OrganizationID: organizationID,
		PlanID:         plan.ID,
		Status:         SubscriptionStatusActive,
	})
	if err != nil {
		return fmt.Errorf("upserting free subscription: %w", err)
	}
	return nil
}

func (s *Service) GetSubscription(ctx context.Context, userID, organizationID string) (Subscription, error) {
	isMember, err := s.orgMembers.IsOrgMember(ctx, userID, organizationID)
	if err != nil {
		return Subscription{}, fmt.Errorf("checking org membership: %w", err)
	}
	if !isMember {
		return Subscription{}, ErrNotAnOrgMember
	}
	return s.repo.FindSubscriptionByOrganization(ctx, organizationID)
}

// planLimit returns a plan's fixed limit column for assetType, nil
// meaning unlimited.
func planLimit(plan Plan, assetType string) *int {
	switch assetType {
	case AssetTypeProject:
		return plan.ProjectsLimit
	case AssetTypeUser:
		return plan.UsersLimit
	case AssetTypeStorageGB:
		return plan.StorageLimitGB
	case AssetTypePhotoReport:
		return plan.PhotoLimit
	default:
		return nil
	}
}

// CheckEntitlement answers "can organizationID still do one more of
// assetType." If the plan's own column for that asset type is nil,
// it's unlimited outright — no row needed. Otherwise the limit is the
// sum of every usage_counters row's Amount (UpsertSubscription seeds
// one row equal to the plan's column as the baseline grant, and each
// add-on purchase is its own extra row — see Repository's own
// comment), not the plan's column added on top of that sum, which
// would double it; a subscription not yet seeded (defensively) falls
// back to the plan's column alone. Used sums every row's Used.
func (s *Service) CheckEntitlement(ctx context.Context, organizationID, assetType string) (Entitlement, error) {
	sub, err := s.repo.FindSubscriptionByOrganization(ctx, organizationID)
	if err != nil {
		return Entitlement{}, err
	}
	plan, err := s.repo.FindPlanByID(ctx, sub.PlanID)
	if err != nil {
		return Entitlement{}, err
	}

	baseLimit := planLimit(plan, assetType)
	if baseLimit == nil {
		return Entitlement{AssetType: assetType, Limit: nil, Allowed: true}, nil
	}

	totalAmount, totalUsed, err := s.repo.SumUsageCounters(ctx, organizationID, assetType)
	if err != nil {
		return Entitlement{}, fmt.Errorf("summing usage counters: %w", err)
	}
	limit := totalAmount
	if limit == 0 {
		limit = *baseLimit
	}

	return Entitlement{AssetType: assetType, Limit: &limit, Used: totalUsed, Allowed: totalUsed < limit}, nil
}

// assetTypes lists every usage_counters.asset_type the entitlements
// engine tracks (see CheckEntitlement's own comment on why these four
// mirror the plans table's own limit columns) — the fixed set
// ListEntitlements reports on, in display order.
var assetTypes = []string{AssetTypeProject, AssetTypeUser, AssetTypeStorageGB, AssetTypePhotoReport}

// ListEntitlements is CheckEntitlement for every tracked asset type at
// once — what the billing screen needs to show "X of Y used" for
// projects, users, storage and photos together, behind the same
// membership gate GetSubscription already uses.
func (s *Service) ListEntitlements(ctx context.Context, userID, organizationID string) ([]Entitlement, error) {
	isMember, err := s.orgMembers.IsOrgMember(ctx, userID, organizationID)
	if err != nil {
		return nil, fmt.Errorf("checking org membership: %w", err)
	}
	if !isMember {
		return nil, ErrNotAnOrgMember
	}

	entitlements := make([]Entitlement, 0, len(assetTypes))
	for _, assetType := range assetTypes {
		ent, err := s.CheckEntitlement(ctx, organizationID, assetType)
		if err != nil {
			return nil, fmt.Errorf("checking %s entitlement: %w", assetType, err)
		}
		entitlements = append(entitlements, ent)
	}
	return entitlements, nil
}

// IncrementUsage records delta more of assetType consumed, distributing
// it across the organization's usage_counters rows (oldest grant first,
// each up to its own Amount) — see Repository.IncrementUsage. Other
// modules wiring this in as enforcement (not done in this phase; see
// plan.md) would call CheckEntitlement first and only then this method.
func (s *Service) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	return s.repo.IncrementUsage(ctx, organizationID, assetType, delta)
}

// HasFeature reads a generic plan_features flag (ADR-0010) for
// organizationID's current plan. found is false if the plan has no row
// for featureKey.
func (s *Service) HasFeature(ctx context.Context, organizationID, featureKey string) (value json.RawMessage, found bool, err error) {
	sub, err := s.repo.FindSubscriptionByOrganization(ctx, organizationID)
	if err != nil {
		return nil, false, err
	}
	feature, err := s.repo.FindPlanFeature(ctx, sub.PlanID, featureKey)
	if err != nil {
		if err == ErrPlanNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	return feature.FeatureValue, true, nil
}

// HasPurchased is the port checklists.Service calls to gate a premium
// template: has this organization paid for this specific purchasable.
func (s *Service) HasPurchased(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error) {
	return s.repo.HasSucceededPurchase(ctx, organizationID, purchasableType, purchasableID)
}

// CreateCheckoutLink requires 'billing.manage' (ADR-0021: only the
// organization's admin — by the seed data, only its owner — can
// upgrade), generates a single-use token, and returns this backend's own
// redeem URL. The real Stripe Checkout Session is created lazily, when
// the link is actually redeemed (RedeemCheckoutLink), not here — a
// Checkout Session expires on its own after at most 24 hours, so
// creating it only when the link is about to be opened avoids ever
// handing back a URL that's gone stale before the user gets to it.
func (s *Service) CreateCheckoutLink(ctx context.Context, userID, organizationID, planID, billingCycle string) (string, error) {
	allowed, err := s.orgPerms.CheckOrgPermission(ctx, userID, organizationID, "billing.manage")
	if err != nil {
		return "", fmt.Errorf("checking permission: %w", err)
	}
	if !allowed {
		return "", ErrPermissionDenied
	}
	if _, err := s.repo.FindPlanByID(ctx, planID); err != nil {
		return "", err
	}

	token, err := randomToken()
	if err != nil {
		return "", fmt.Errorf("generating checkout link token: %w", err)
	}

	link := CheckoutLink{
		OrganizationID: organizationID, UserID: userID, PlanID: planID, BillingCycle: billingCycle,
		TokenHash: hashToken(token), ExpiresAt: time.Now().Add(checkoutLinkTTL),
	}
	if _, err := s.repo.CreateCheckoutLink(ctx, link); err != nil {
		return "", fmt.Errorf("creating checkout link: %w", err)
	}

	return fmt.Sprintf("%s/billing/checkout/%s", s.apiBaseURL, token), nil
}

// RedeemCheckoutLink consumes a single-use token (rejecting it if
// missing, expired, or already used), then creates the real Stripe
// Checkout Session for the link's organization/plan/billing cycle and
// returns its hosted URL for the caller to redirect to.
func (s *Service) RedeemCheckoutLink(ctx context.Context, token string) (string, error) {
	link, err := s.repo.FindCheckoutLinkByTokenHash(ctx, hashToken(token))
	if err != nil {
		return "", err
	}
	if link.UsedAt != nil {
		return "", ErrCheckoutLinkAlreadyUsed
	}
	if time.Now().After(link.ExpiresAt) {
		return "", ErrCheckoutLinkExpired
	}

	plan, err := s.repo.FindPlanByID(ctx, link.PlanID)
	if err != nil {
		return "", err
	}
	stripePriceID := plan.StripeMonthlyPriceID
	if link.BillingCycle == "annual" {
		stripePriceID = plan.StripeAnnualPriceID
	}

	if err := s.repo.MarkCheckoutLinkUsed(ctx, link.ID); err != nil {
		return "", fmt.Errorf("marking checkout link used: %w", err)
	}

	checkoutURL, err := s.checkoutCreator.CreateCheckoutSession(ctx, CheckoutSessionParams{
		Mode: "subscription", StripePriceID: stripePriceID, Quantity: 1,
		SuccessURL: s.apiBaseURL + "/billing/checkout/success",
		CancelURL:  s.apiBaseURL + "/billing/checkout/canceled",
		Metadata:   map[string]string{"organization_id": link.OrganizationID, "plan_id": link.PlanID, "user_id": link.UserID},
	})
	if err != nil {
		return "", fmt.Errorf("creating Stripe checkout session: %w", err)
	}
	return checkoutURL, nil
}

// --- Stripe webhook handling ---

// HandleWebhook verifies the request's signature, enforces
// (provider, event_id) idempotency against webhook_events, and
// dispatches the event. An unrecognized event type is accepted and
// ignored — Stripe sends many event types this backend doesn't act on,
// and rejecting those would just cause pointless retries.
func (s *Service) HandleWebhook(ctx context.Context, payload []byte, signatureHeader string) error {
	eventID, eventType, data, err := s.webhookVerifier.VerifyAndParse(payload, signatureHeader)
	if err != nil {
		return ErrWebhookSignatureInvalid
	}

	isNew, err := s.repo.IsWebhookEventNew(ctx, "stripe", eventID)
	if err != nil {
		return fmt.Errorf("checking webhook idempotency: %w", err)
	}
	if !isNew {
		return nil
	}

	switch eventType {
	case "checkout.session.completed":
		return s.handleCheckoutSessionCompleted(ctx, data)
	case "customer.subscription.updated", "customer.subscription.deleted":
		return s.handleSubscriptionUpdated(ctx, data)
	case "invoice.paid":
		return s.handleInvoicePaid(ctx, data)
	default:
		return nil
	}
}

type checkoutSessionPayload struct {
	Mode          string            `json:"mode"`
	Metadata      map[string]string `json:"metadata"`
	AmountTotal   int64             `json:"amount_total"`
	PaymentIntent struct {
		ID string `json:"id"`
	} `json:"payment_intent"`
	Subscription struct {
		ID string `json:"id"`
	} `json:"subscription"`
}

func (s *Service) handleCheckoutSessionCompleted(ctx context.Context, data []byte) error {
	var session checkoutSessionPayload
	if err := json.Unmarshal(data, &session); err != nil {
		return fmt.Errorf("decoding checkout session: %w", err)
	}

	organizationID := session.Metadata["organization_id"]
	userID := session.Metadata["user_id"]

	if session.Mode == "subscription" {
		planID := session.Metadata["plan_id"]
		_, err := s.repo.UpsertSubscription(ctx, Subscription{
			OrganizationID: organizationID, PlanID: planID,
			StripeSubscriptionID: session.Subscription.ID, Status: SubscriptionStatusActive,
		})
		if err != nil {
			return err
		}
		s.sendPurchaseReceiptEmail(ctx, userID, organizationID, session.AmountTotal)
		return nil
	}

	// mode == "payment": a one-off purchase (checklist_template or
	// storage_addon), identified by metadata set when the Checkout
	// Session was created.
	purchasableType := session.Metadata["purchasable_type"]
	purchasableID := session.Metadata["purchasable_id"]
	purchase, err := s.repo.CreatePurchase(ctx, Purchase{
		OrganizationID: organizationID, UserID: userID,
		PurchasableType: purchasableType, PurchasableID: &purchasableID,
		StripePaymentIntentID: session.PaymentIntent.ID,
		AmountCents:           int(session.AmountTotal), Currency: "usd", Status: PurchaseStatusSucceeded,
	})
	if err != nil {
		return fmt.Errorf("recording purchase: %w", err)
	}

	if purchasableType == PurchasableStorageAddon {
		amount, err := addonAmount(session.Metadata["addon_amount"])
		if err != nil {
			return err
		}
		if err := s.repo.GrantUsageAddon(ctx, organizationID, AssetTypeStorageGB, amount, purchase.ID); err != nil {
			return fmt.Errorf("granting storage add-on: %w", err)
		}
	}
	s.sendPurchaseReceiptEmail(ctx, userID, organizationID, session.AmountTotal)
	return nil
}

type subscriptionPayload struct {
	ID                string `json:"id"`
	Status            string `json:"status"`
	CurrentPeriodEnd  int64  `json:"current_period_end"`
	CancelAtPeriodEnd bool   `json:"cancel_at_period_end"`
	TrialEnd          int64  `json:"trial_end"`
}

func (s *Service) handleSubscriptionUpdated(ctx context.Context, data []byte) error {
	var sub subscriptionPayload
	if err := json.Unmarshal(data, &sub); err != nil {
		return fmt.Errorf("decoding subscription: %w", err)
	}

	existing, err := s.repo.FindSubscriptionByStripeID(ctx, sub.ID)
	if err != nil {
		if err == ErrSubscriptionNotFound {
			return ErrUnmappedStripeSubscription
		}
		return err
	}

	existing.Status = sub.Status
	existing.CancelAtPeriodEnd = sub.CancelAtPeriodEnd
	existing.CurrentPeriodEnd = unixPtr(sub.CurrentPeriodEnd)
	existing.TrialEndsAt = unixPtr(sub.TrialEnd)
	_, err = s.repo.UpsertSubscription(ctx, existing)
	return err
}

type invoicePayload struct {
	ID           string `json:"id"`
	AmountPaid   int64  `json:"amount_paid"`
	Subscription struct {
		ID string `json:"id"`
	} `json:"subscription"`
}

func (s *Service) handleInvoicePaid(ctx context.Context, data []byte) error {
	var inv invoicePayload
	if err := json.Unmarshal(data, &inv); err != nil {
		return fmt.Errorf("decoding invoice: %w", err)
	}
	if inv.Subscription.ID == "" {
		return nil // a one-off invoice with no subscription: nothing to attribute it to here
	}

	sub, err := s.repo.FindSubscriptionByStripeID(ctx, inv.Subscription.ID)
	if err != nil {
		if err == ErrSubscriptionNotFound {
			return ErrUnmappedStripeSubscription
		}
		return err
	}

	// A recurring charge has no acting user; attribute it to the
	// organization's owner (see OwnerLookup).
	ownerID, err := s.ownerLookup.FindOwnerUserID(ctx, sub.OrganizationID)
	if err != nil {
		return fmt.Errorf("finding organization owner: %w", err)
	}

	_, err = s.repo.CreatePurchase(ctx, Purchase{
		OrganizationID: sub.OrganizationID, UserID: ownerID, SubscriptionID: &sub.ID,
		PurchasableType: PurchasableSubscriptionInvoice, StripeInvoiceID: inv.ID,
		AmountCents: int(inv.AmountPaid), Currency: "usd", Status: PurchaseStatusSucceeded,
	})
	if err != nil {
		return err
	}
	s.sendPurchaseReceiptEmail(ctx, ownerID, sub.OrganizationID, inv.AmountPaid)
	return nil
}

// sendPurchaseReceiptEmail is best-effort (ADR-0012), the same
// reasoning as sessions.Service's welcome email: a failed/unconfigured
// send, or a userID this module can't resolve to an email, must never
// fail the webhook handler that already recorded the purchase itself.
func (s *Service) sendPurchaseReceiptEmail(ctx context.Context, userID, organizationID string, amountCents int64) {
	to, err := s.userEmail.FindUserEmail(ctx, userID)
	if err != nil || to == "" {
		return
	}
	billingURL := s.webBaseURL + "/orgs/" + organizationID + "/billing"
	_ = s.email.Send(ctx, to, purchaseReceiptEmailSubject(), purchaseReceiptEmailHTML(amountCents, billingURL), purchaseReceiptEmailText(amountCents, billingURL))
}

func unixPtr(seconds int64) *time.Time {
	if seconds == 0 {
		return nil
	}
	t := time.Unix(seconds, 0)
	return &t
}

func addonAmount(raw string) (int, error) {
	var amount int
	if _, err := fmt.Sscanf(raw, "%d", &amount); err != nil {
		return 0, fmt.Errorf("parsing addon_amount metadata %q: %w", raw, err)
	}
	return amount, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
