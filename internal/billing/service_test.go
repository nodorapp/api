package billing

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// --- fakes ---

type fakeRepository struct {
	plans         map[string]Plan
	planFeatures  map[string]PlanFeature  // "planID|featureKey"
	subscriptions map[string]Subscription // keyed by organizationID
	purchases     map[string]Purchase
	usageCounters map[string]UsageCounter
	webhookEvents map[string]bool         // "provider|eventID"
	checkoutLinks map[string]CheckoutLink // keyed by tokenHash
	nextSeq       int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		plans: map[string]Plan{}, planFeatures: map[string]PlanFeature{},
		subscriptions: map[string]Subscription{}, purchases: map[string]Purchase{},
		usageCounters: map[string]UsageCounter{}, webhookEvents: map[string]bool{},
		checkoutLinks: map[string]CheckoutLink{},
	}
}

func (f *fakeRepository) nextID(prefix string) string {
	f.nextSeq++
	return prefix + "-" + string(rune('0'+f.nextSeq))
}

func (f *fakeRepository) ListActivePlans(ctx context.Context) ([]Plan, error) {
	var plans []Plan
	for _, p := range f.plans {
		if p.IsActive {
			plans = append(plans, p)
		}
	}
	return plans, nil
}

func (f *fakeRepository) FindPlanByID(ctx context.Context, planID string) (Plan, error) {
	p, ok := f.plans[planID]
	if !ok {
		return Plan{}, ErrPlanNotFound
	}
	return p, nil
}

func (f *fakeRepository) FindPlanBySlug(ctx context.Context, slug string) (Plan, error) {
	for _, p := range f.plans {
		if p.Slug == slug {
			return p, nil
		}
	}
	return Plan{}, ErrPlanNotFound
}

func (f *fakeRepository) FindPlanFeature(ctx context.Context, planID, featureKey string) (PlanFeature, error) {
	feat, ok := f.planFeatures[planID+"|"+featureKey]
	if !ok {
		return PlanFeature{}, ErrPlanNotFound
	}
	return feat, nil
}

func (f *fakeRepository) FindSubscriptionByOrganization(ctx context.Context, organizationID string) (Subscription, error) {
	s, ok := f.subscriptions[organizationID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	return s, nil
}

func (f *fakeRepository) FindSubscriptionByStripeID(ctx context.Context, stripeSubscriptionID string) (Subscription, error) {
	for _, s := range f.subscriptions {
		if s.StripeSubscriptionID == stripeSubscriptionID {
			return s, nil
		}
	}
	return Subscription{}, ErrSubscriptionNotFound
}

func (f *fakeRepository) UpsertSubscription(ctx context.Context, s Subscription) (Subscription, error) {
	if existing, ok := f.subscriptions[s.OrganizationID]; ok {
		s.ID = existing.ID
		if s.StripeSubscriptionID == "" {
			s.StripeSubscriptionID = existing.StripeSubscriptionID
		}
	} else {
		s.ID = f.nextID("sub")
	}
	f.subscriptions[s.OrganizationID] = s
	return s, nil
}

func (f *fakeRepository) CreatePurchase(ctx context.Context, p Purchase) (Purchase, error) {
	p.ID = f.nextID("purchase")
	f.purchases[p.ID] = p
	return p, nil
}

func (f *fakeRepository) GrantUsageAddon(ctx context.Context, organizationID, assetType string, amount int, purchaseID string) error {
	id := f.nextID("usage")
	f.usageCounters[id] = UsageCounter{ID: id, OrganizationID: organizationID, AssetType: assetType, Amount: amount, PurchaseID: &purchaseID}
	return nil
}

func (f *fakeRepository) SumUsageCounters(ctx context.Context, organizationID, assetType string) (int, int, error) {
	var amount, used int
	for _, c := range f.usageCounters {
		if c.OrganizationID == organizationID && c.AssetType == assetType {
			amount += c.Amount
			used += c.Used
		}
	}
	return amount, used, nil
}

func (f *fakeRepository) IncrementUsage(ctx context.Context, organizationID, assetType string, delta int) error {
	for id, c := range f.usageCounters {
		if c.OrganizationID == organizationID && c.AssetType == assetType {
			c.Used += delta
			f.usageCounters[id] = c
			return nil
		}
	}
	return nil
}

func (f *fakeRepository) HasSucceededPurchase(ctx context.Context, organizationID, purchasableType, purchasableID string) (bool, error) {
	for _, p := range f.purchases {
		if p.OrganizationID == organizationID && p.PurchasableType == purchasableType &&
			p.PurchasableID != nil && *p.PurchasableID == purchasableID && p.Status == PurchaseStatusSucceeded {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeRepository) IsWebhookEventNew(ctx context.Context, provider, eventID string) (bool, error) {
	key := provider + "|" + eventID
	if f.webhookEvents[key] {
		return false, nil
	}
	f.webhookEvents[key] = true
	return true, nil
}

func (f *fakeRepository) CreateCheckoutLink(ctx context.Context, link CheckoutLink) (CheckoutLink, error) {
	link.ID = f.nextID("link")
	f.checkoutLinks[link.TokenHash] = link
	return link, nil
}

func (f *fakeRepository) FindCheckoutLinkByTokenHash(ctx context.Context, tokenHash string) (CheckoutLink, error) {
	link, ok := f.checkoutLinks[tokenHash]
	if !ok {
		return CheckoutLink{}, ErrCheckoutLinkNotFound
	}
	return link, nil
}

func (f *fakeRepository) MarkCheckoutLinkUsed(ctx context.Context, linkID string) error {
	for hash, link := range f.checkoutLinks {
		if link.ID == linkID {
			now := time.Now()
			link.UsedAt = &now
			f.checkoutLinks[hash] = link
			return nil
		}
	}
	return nil
}

type fakeOrgPerms struct {
	granted map[string]bool // "userID|orgID|key"
}

func (f fakeOrgPerms) CheckOrgPermission(ctx context.Context, userID, organizationID, permissionKey string) (bool, error) {
	return f.granted[userID+"|"+organizationID+"|"+permissionKey], nil
}

type fakeOrgMembers struct {
	members map[string]bool // "userID|orgID"
}

func (f fakeOrgMembers) IsOrgMember(ctx context.Context, userID, organizationID string) (bool, error) {
	return f.members[userID+"|"+organizationID], nil
}

type fakeOwnerLookup struct {
	owners map[string]string // orgID -> userID
}

func (f fakeOwnerLookup) FindOwnerUserID(ctx context.Context, organizationID string) (string, error) {
	owner, ok := f.owners[organizationID]
	if !ok {
		return "", errors.New("no owner")
	}
	return owner, nil
}

// fakeUserEmailLookup resolves every userID to "<userID>@example.com" — a
// deterministic email that's enough for a purchase-receipt send to have
// somewhere to go, without a real UserEmailLookup.
type fakeUserEmailLookup struct{}

func (f fakeUserEmailLookup) FindUserEmail(ctx context.Context, userID string) (string, error) {
	return userID + "@example.com", nil
}

// fakeEmailSender records every send instead of delivering anything —
// enough for tests to assert a purchase receipt was (or wasn't) sent,
// without a real EmailSender.
type fakeEmailSender struct {
	sent []string // recipient addresses
}

func (f *fakeEmailSender) Send(ctx context.Context, to, subject, htmlBody, textBody string) error {
	f.sent = append(f.sent, to)
	return nil
}

type fakeWebhookPayload struct {
	EventID   string          `json:"event_id"`
	EventType string          `json:"event_type"`
	Data      json.RawMessage `json:"data"`
}

type fakeWebhookVerifier struct {
	failSignature bool
}

func (f fakeWebhookVerifier) VerifyAndParse(payload []byte, signatureHeader string) (string, string, []byte, error) {
	if f.failSignature {
		return "", "", nil, errors.New("bad signature")
	}
	var p fakeWebhookPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return "", "", nil, err
	}
	return p.EventID, p.EventType, p.Data, nil
}

func fakeWebhookPayloadBytes(t *testing.T, eventID, eventType, data string) []byte {
	t.Helper()
	b, err := json.Marshal(fakeWebhookPayload{EventID: eventID, EventType: eventType, Data: json.RawMessage(data)})
	if err != nil {
		t.Fatalf("marshaling fake webhook payload: %v", err)
	}
	return b
}

type fakeCheckoutCreator struct {
	url string
	err error
}

func (f fakeCheckoutCreator) CreateCheckoutSession(ctx context.Context, params CheckoutSessionParams) (string, error) {
	return f.url, f.err
}

func newTestService(repo Repository, orgGranted, orgMembers map[string]bool, owners map[string]string, failSignature bool, checkoutURL string) *Service {
	return NewService(repo, fakeOrgPerms{granted: orgGranted}, fakeOrgMembers{members: orgMembers},
		fakeOwnerLookup{owners: owners}, fakeUserEmailLookup{}, &fakeEmailSender{}, fakeWebhookVerifier{failSignature: failSignature},
		fakeCheckoutCreator{url: checkoutURL}, "https://api.nodora.test", "http://localhost:5173")
}

// --- tests ---

func TestService_CheckEntitlement_UnlimitedPlanAlwaysAllowed(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true} // every limit column nil
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}

	svc := newTestService(repo, nil, nil, nil, false, "")
	ent, err := svc.CheckEntitlement(context.Background(), "org-1", AssetTypeProject)
	if err != nil {
		t.Fatalf("CheckEntitlement: %v", err)
	}
	if !ent.Allowed || ent.Limit != nil {
		t.Fatalf("expected unlimited allowance, got %+v", ent)
	}
}

func TestService_CheckEntitlement_RespectsPlanLimitAndAddon(t *testing.T) {
	repo := newFakeRepository()
	limit := 2
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true, ProjectsLimit: &limit}
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}
	repo.usageCounters["baseline"] = UsageCounter{ID: "baseline", OrganizationID: "org-1", AssetType: AssetTypeProject, Amount: 2, Used: 2}

	svc := newTestService(repo, nil, nil, nil, false, "")

	ent, err := svc.CheckEntitlement(context.Background(), "org-1", AssetTypeProject)
	if err != nil {
		t.Fatalf("CheckEntitlement: %v", err)
	}
	if ent.Allowed {
		t.Fatalf("expected at-limit organization to be disallowed, got %+v", ent)
	}

	// An add-on purchase grants more room on top of the plan's own limit.
	repo.usageCounters["addon"] = UsageCounter{ID: "addon", OrganizationID: "org-1", AssetType: AssetTypeProject, Amount: 1, Used: 0}
	ent, err = svc.CheckEntitlement(context.Background(), "org-1", AssetTypeProject)
	if err != nil {
		t.Fatalf("CheckEntitlement after addon: %v", err)
	}
	if !ent.Allowed || ent.Limit == nil || *ent.Limit != 3 {
		t.Fatalf("expected addon to raise the limit to 3, got %+v", ent)
	}
}

func TestService_HasFeature_FoundAndNotFound(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true}
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}
	repo.planFeatures["plan-1|white_label"] = PlanFeature{PlanID: "plan-1", FeatureKey: "white_label", FeatureValue: json.RawMessage(`true`)}

	svc := newTestService(repo, nil, nil, nil, false, "")

	_, found, err := svc.HasFeature(context.Background(), "org-1", "white_label")
	if err != nil || !found {
		t.Fatalf("expected feature found, got found=%v err=%v", found, err)
	}
	_, found, err = svc.HasFeature(context.Background(), "org-1", "api_access")
	if err != nil || found {
		t.Fatalf("expected feature not found, got found=%v err=%v", found, err)
	}
}

func TestService_CreateCheckoutLink_RequiresBillingManage(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true}

	svc := newTestService(repo, nil, nil, nil, false, "")
	_, err := svc.CreateCheckoutLink(context.Background(), "user-1", "org-1", "plan-1", "monthly")
	if !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}

	granted := map[string]bool{"user-1|org-1|billing.manage": true}
	svc = newTestService(repo, granted, nil, nil, false, "")
	url, err := svc.CreateCheckoutLink(context.Background(), "user-1", "org-1", "plan-1", "monthly")
	if err != nil {
		t.Fatalf("CreateCheckoutLink: %v", err)
	}
	if url == "" {
		t.Fatal("expected a non-empty redeem URL")
	}
}

func TestService_RedeemCheckoutLink_SingleUseAndExpiry(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true, StripeMonthlyPriceID: "price_123"}
	granted := map[string]bool{"user-1|org-1|billing.manage": true}
	svc := newTestService(repo, granted, nil, nil, false, "https://checkout.stripe.com/session")

	redeemURL, err := svc.CreateCheckoutLink(context.Background(), "user-1", "org-1", "plan-1", "monthly")
	if err != nil {
		t.Fatalf("CreateCheckoutLink: %v", err)
	}
	token := redeemURL[len("https://api.nodora.test/billing/checkout/"):]

	checkoutURL, err := svc.RedeemCheckoutLink(context.Background(), token)
	if err != nil {
		t.Fatalf("RedeemCheckoutLink: %v", err)
	}
	if checkoutURL != "https://checkout.stripe.com/session" {
		t.Fatalf("unexpected checkout URL: %s", checkoutURL)
	}

	if _, err := svc.RedeemCheckoutLink(context.Background(), token); !errors.Is(err, ErrCheckoutLinkAlreadyUsed) {
		t.Fatalf("expected ErrCheckoutLinkAlreadyUsed on reuse, got %v", err)
	}

	// A fresh link with an already-elapsed TTL is rejected as expired.
	redeemURL, err = svc.CreateCheckoutLink(context.Background(), "user-1", "org-1", "plan-1", "monthly")
	if err != nil {
		t.Fatalf("CreateCheckoutLink: %v", err)
	}
	expiredToken := redeemURL[len("https://api.nodora.test/billing/checkout/"):]
	for hash, link := range repo.checkoutLinks {
		if link.ID != "" {
			link.ExpiresAt = time.Now().Add(-time.Minute)
			repo.checkoutLinks[hash] = link
		}
	}
	if _, err := svc.RedeemCheckoutLink(context.Background(), expiredToken); !errors.Is(err, ErrCheckoutLinkExpired) {
		t.Fatalf("expected ErrCheckoutLinkExpired, got %v", err)
	}
}

func TestService_HandleWebhook_IdempotentAndRejectsBadSignature(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true}
	svc := newTestService(repo, nil, nil, nil, false, "")

	payload := fakeWebhookPayloadBytes(t, "evt_1", "checkout.session.completed",
		`{"mode":"subscription","metadata":{"organization_id":"org-1","plan_id":"plan-1"},"subscription":{"id":"sub_123"}}`)

	if err := svc.HandleWebhook(context.Background(), payload, "sig"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if _, ok := repo.subscriptions["org-1"]; !ok {
		t.Fatal("expected a subscription to be created")
	}

	// Stripe's own retry of the same event is a no-op, not an error.
	repo.subscriptions["org-1"] = Subscription{} // tamper to prove the second call is skipped, not reapplied
	if err := svc.HandleWebhook(context.Background(), payload, "sig"); err != nil {
		t.Fatalf("HandleWebhook (duplicate): %v", err)
	}
	if repo.subscriptions["org-1"].PlanID != "" {
		t.Fatal("expected the duplicate event to be ignored, not reprocessed")
	}

	badSigSvc := newTestService(repo, nil, nil, nil, true, "")
	if err := badSigSvc.HandleWebhook(context.Background(), payload, "bad-sig"); !errors.Is(err, ErrWebhookSignatureInvalid) {
		t.Fatalf("expected ErrWebhookSignatureInvalid, got %v", err)
	}
}

func TestService_HandleWebhook_CheckoutSessionCompleted_OneOffPurchaseAndStorageAddon(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil, nil, false, "")

	payload := fakeWebhookPayloadBytes(t, "evt_2", "checkout.session.completed", `{
		"mode": "payment",
		"amount_total": 500,
		"metadata": {
			"organization_id": "org-1", "user_id": "user-1",
			"purchasable_type": "storage_addon", "purchasable_id": "addon-1", "addon_amount": "10"
		},
		"payment_intent": {"id": "pi_123"}
	}`)

	if err := svc.HandleWebhook(context.Background(), payload, "sig"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}

	var found bool
	for _, p := range repo.purchases {
		if p.PurchasableType == PurchasableStorageAddon && p.AmountCents == 500 {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a storage_addon purchase to be recorded")
	}

	totalAmount, _, err := svc.repo.SumUsageCounters(context.Background(), "org-1", AssetTypeStorageGB)
	if err != nil {
		t.Fatalf("SumUsageCounters: %v", err)
	}
	if totalAmount != 10 {
		t.Fatalf("expected the storage add-on to grant 10 GB, got %d", totalAmount)
	}
}

func TestService_HandleWebhook_SubscriptionUpdated_RequiresKnownStripeID(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, nil, nil, nil, false, "")

	payload := fakeWebhookPayloadBytes(t, "evt_3", "customer.subscription.updated",
		`{"id":"sub_unknown","status":"active","cancel_at_period_end":false}`)
	if err := svc.HandleWebhook(context.Background(), payload, "sig"); !errors.Is(err, ErrUnmappedStripeSubscription) {
		t.Fatalf("expected ErrUnmappedStripeSubscription, got %v", err)
	}

	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1", StripeSubscriptionID: "sub_known", Status: SubscriptionStatusActive}
	payload = fakeWebhookPayloadBytes(t, "evt_4", "customer.subscription.updated",
		`{"id":"sub_known","status":"past_due","cancel_at_period_end":true}`)
	if err := svc.HandleWebhook(context.Background(), payload, "sig"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	updated := repo.subscriptions["org-1"]
	if updated.Status != SubscriptionStatusPastDue || !updated.CancelAtPeriodEnd {
		t.Fatalf("expected the subscription to be updated in place, got %+v", updated)
	}
}

func TestService_HandleWebhook_InvoicePaid_AttributesToOrganizationOwner(t *testing.T) {
	repo := newFakeRepository()
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1", StripeSubscriptionID: "sub_known"}
	svc := newTestService(repo, nil, nil, map[string]string{"org-1": "owner-1"}, false, "")

	payload := fakeWebhookPayloadBytes(t, "evt_5", "invoice.paid", `{"id":"in_123","amount_paid":4900,"subscription":{"id":"sub_known"}}`)
	if err := svc.HandleWebhook(context.Background(), payload, "sig"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}

	var found bool
	for _, p := range repo.purchases {
		if p.PurchasableType == PurchasableSubscriptionInvoice && p.UserID == "owner-1" && p.AmountCents == 4900 {
			found = true
		}
	}
	if !found {
		t.Fatal("expected the recurring charge to be attributed to the organization's owner")
	}
}

func TestService_ListEntitlements_RequiresOrgMembership(t *testing.T) {
	repo := newFakeRepository()
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true} // every limit column nil
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}

	svc := newTestService(repo, nil, nil, nil, false, "")
	if _, err := svc.ListEntitlements(context.Background(), "user-1", "org-1"); !errors.Is(err, ErrNotAnOrgMember) {
		t.Fatalf("expected ErrNotAnOrgMember, got %v", err)
	}
}

func TestService_ListEntitlements_ReturnsOneEntryPerAssetType(t *testing.T) {
	repo := newFakeRepository()
	limit := 3
	repo.plans["plan-1"] = Plan{ID: "plan-1", IsActive: true, ProjectsLimit: &limit}
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}
	repo.usageCounters["baseline"] = UsageCounter{ID: "baseline", OrganizationID: "org-1", AssetType: AssetTypeProject, Amount: 3, Used: 2}

	svc := newTestService(repo, nil, map[string]bool{"user-1|org-1": true}, nil, false, "")
	entitlements, err := svc.ListEntitlements(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("ListEntitlements: %v", err)
	}
	if len(entitlements) != len(assetTypes) {
		t.Fatalf("len(entitlements) = %d, want %d", len(entitlements), len(assetTypes))
	}

	var projectEnt *Entitlement
	for i := range entitlements {
		if entitlements[i].AssetType == AssetTypeProject {
			projectEnt = &entitlements[i]
		}
	}
	if projectEnt == nil {
		t.Fatal("expected a project entitlement in the result")
	}
	if projectEnt.Used != 2 || projectEnt.Limit == nil || *projectEnt.Limit != 3 || !projectEnt.Allowed {
		t.Fatalf("unexpected project entitlement: %+v", projectEnt)
	}
}

func TestService_GetSubscription_RequiresOrgMembership(t *testing.T) {
	repo := newFakeRepository()
	repo.subscriptions["org-1"] = Subscription{ID: "sub-1", OrganizationID: "org-1", PlanID: "plan-1"}

	svc := newTestService(repo, nil, nil, nil, false, "")
	if _, err := svc.GetSubscription(context.Background(), "user-1", "org-1"); !errors.Is(err, ErrNotAnOrgMember) {
		t.Fatalf("expected ErrNotAnOrgMember, got %v", err)
	}

	svc = newTestService(repo, nil, map[string]bool{"user-1|org-1": true}, nil, false, "")
	sub, err := svc.GetSubscription(context.Background(), "user-1", "org-1")
	if err != nil {
		t.Fatalf("GetSubscription: %v", err)
	}
	if sub.ID != "sub-1" {
		t.Fatalf("unexpected subscription: %+v", sub)
	}
}
