// Package http is the HTTP adapter for the billing module (ADR-0016):
// it translates requests into calls on billing.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nodorapp/api/internal/billing"
	"github.com/nodorapp/api/internal/platform/auth"
)

type Handlers struct {
	service *billing.Service
}

func NewHandlers(service *billing.Service) *Handlers {
	return &Handlers{service: service}
}

// Register wires billing's routes. listPlans, redeemCheckoutLink, and
// stripeWebhook are deliberately NOT behind requireAuth: plan pricing
// is public, a checkout link's own single-use token is its credential
// (ADR-0021), and a Stripe webhook authenticates itself by signature,
// not a user session — the same reasoning that already exempts
// GET /healthz in cmd/api/main.go.
func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /plans", h.listPlans)
	mux.HandleFunc("GET /billing/checkout/{token}", h.redeemCheckoutLink)
	mux.HandleFunc("POST /webhooks/stripe", h.stripeWebhook)

	mux.Handle("GET /organizations/{id}/subscription", requireAuth(http.HandlerFunc(h.getSubscription)))
	mux.Handle("GET /organizations/{id}/usage", requireAuth(http.HandlerFunc(h.listEntitlements)))
	mux.Handle("POST /organizations/{id}/billing/checkout-link", requireAuth(http.HandlerFunc(h.createCheckoutLink)))
}

type planResponse struct {
	ID                string `json:"id"`
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	MonthlyPriceCents int    `json:"monthly_price_cents"`
	AnnualPriceCents  *int   `json:"annual_price_cents,omitempty"`
	ProjectsLimit     *int   `json:"projects_limit,omitempty"`
	UsersLimit        *int   `json:"users_limit,omitempty"`
	StorageLimitGB    *int   `json:"storage_limit_gb,omitempty"`
	PhotoLimit        *int   `json:"photo_limit,omitempty"`
}

func toPlanResponse(p billing.Plan) planResponse {
	return planResponse{
		ID: p.ID, Slug: p.Slug, Name: p.Name, MonthlyPriceCents: p.MonthlyPriceCents, AnnualPriceCents: p.AnnualPriceCents,
		ProjectsLimit: p.ProjectsLimit, UsersLimit: p.UsersLimit, StorageLimitGB: p.StorageLimitGB, PhotoLimit: p.PhotoLimit,
	}
}

func (h *Handlers) listPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := h.service.ListPlans(r.Context())
	if err != nil {
		writeBillingError(w, err)
		return
	}
	resp := make([]planResponse, 0, len(plans))
	for _, p := range plans {
		resp = append(resp, toPlanResponse(p))
	}
	writeJSON(w, http.StatusOK, resp)
}

type subscriptionResponse struct {
	ID                string `json:"id"`
	OrganizationID    string `json:"organization_id"`
	PlanID            string `json:"plan_id"`
	Status            string `json:"status"`
	CancelAtPeriodEnd bool   `json:"cancel_at_period_end"`
}

func (h *Handlers) getSubscription(w http.ResponseWriter, r *http.Request) {
	sub, err := h.service.GetSubscription(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, subscriptionResponse{
		ID: sub.ID, OrganizationID: sub.OrganizationID, PlanID: sub.PlanID,
		Status: sub.Status, CancelAtPeriodEnd: sub.CancelAtPeriodEnd,
	})
}

type entitlementResponse struct {
	AssetType string `json:"asset_type"`
	Limit     *int   `json:"limit,omitempty"`
	Used      int    `json:"used"`
	Allowed   bool   `json:"allowed"`
}

func (h *Handlers) listEntitlements(w http.ResponseWriter, r *http.Request) {
	entitlements, err := h.service.ListEntitlements(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	resp := make([]entitlementResponse, 0, len(entitlements))
	for _, ent := range entitlements {
		resp = append(resp, entitlementResponse{AssetType: ent.AssetType, Limit: ent.Limit, Used: ent.Used, Allowed: ent.Allowed})
	}
	writeJSON(w, http.StatusOK, resp)
}

type checkoutLinkRequest struct {
	PlanID       string `json:"plan_id"`
	BillingCycle string `json:"billing_cycle"`
}

func (h *Handlers) createCheckoutLink(w http.ResponseWriter, r *http.Request) {
	var req checkoutLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	url, err := h.service.CreateCheckoutLink(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.PlanID, req.BillingCycle)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"checkout_url": url})
}

func (h *Handlers) redeemCheckoutLink(w http.ResponseWriter, r *http.Request) {
	checkoutURL, err := h.service.RedeemCheckoutLink(r.Context(), r.PathValue("token"))
	if err != nil {
		writeBillingError(w, err)
		return
	}
	http.Redirect(w, r, checkoutURL, http.StatusFound)
}

func (h *Handlers) stripeWebhook(w http.ResponseWriter, r *http.Request) {
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "reading request body", http.StatusBadRequest)
		return
	}
	if err := h.service.HandleWebhook(r.Context(), payload, r.Header.Get("Stripe-Signature")); err != nil {
		writeBillingError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func writeBillingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, billing.ErrPlanNotFound),
		errors.Is(err, billing.ErrSubscriptionNotFound),
		errors.Is(err, billing.ErrCheckoutLinkNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, billing.ErrNotAnOrgMember),
		errors.Is(err, billing.ErrPermissionDenied):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, billing.ErrCheckoutLinkExpired),
		errors.Is(err, billing.ErrCheckoutLinkAlreadyUsed):
		http.Error(w, err.Error(), http.StatusGone)
	case errors.Is(err, billing.ErrWebhookSignatureInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		// A Stripe webhook that fails for any other reason returns 500 so
		// Stripe retries it on its own schedule, instead of the event
		// being silently lost.
		http.Error(w, "operation failed", http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
