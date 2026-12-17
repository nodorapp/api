// Package http is the HTTP adapter for the checklists module (ADR-0016):
// it translates requests into calls on checklists.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nodorapp/api/internal/checklists"
	"github.com/nodorapp/api/internal/platform/auth"
)

type Handlers struct {
	service *checklists.Service
}

func NewHandlers(service *checklists.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("POST /checklist-templates", requireAuth(http.HandlerFunc(h.createTemplate)))
	mux.Handle("GET /checklist-templates/{id}", requireAuth(http.HandlerFunc(h.getTemplate)))
	mux.Handle("PATCH /checklist-templates/{id}", requireAuth(http.HandlerFunc(h.updateTemplate)))
	mux.Handle("DELETE /checklist-templates/{id}", requireAuth(http.HandlerFunc(h.archiveTemplate)))
	mux.Handle("PUT /checklist-templates/{id}/pricing", requireAuth(http.HandlerFunc(h.setTemplatePricing)))
	mux.Handle("GET /organizations/{orgId}/checklist-templates", requireAuth(http.HandlerFunc(h.listTemplates)))

	mux.Handle("POST /projects/{id}/checklists", requireAuth(http.HandlerFunc(h.createChecklist)))
	mux.Handle("GET /projects/{id}/checklists", requireAuth(http.HandlerFunc(h.listChecklists)))
	mux.Handle("GET /checklists/{checklistId}", requireAuth(http.HandlerFunc(h.getChecklist)))
	mux.Handle("POST /checklists/{checklistId}/finish", requireAuth(http.HandlerFunc(h.finishChecklist)))
	mux.Handle("POST /checklists/{checklistId}/versions", requireAuth(http.HandlerFunc(h.createChecklistVersion)))
	mux.Handle("PATCH /checklists/{checklistId}/items/{itemId}", requireAuth(http.HandlerFunc(h.fillChecklistItem)))
}

// --- templates ---

type templateResponse struct {
	ID             string   `json:"id"`
	OrganizationID *string  `json:"organization_id,omitempty"`
	RootUUID       string   `json:"root_uuid"`
	Version        int      `json:"version"`
	IsCurrent      bool     `json:"is_current"`
	Name           string   `json:"name"`
	Norm           string   `json:"norm,omitempty"`
	IsMaster       bool     `json:"is_master"`
	IsArchived     bool     `json:"is_archived"`
	Items          []string `json:"items,omitempty"`
	// ItemCount is always right, whether or not Items was filled in — the
	// list endpoint omits Items to stay light (no per-item text for every
	// template in an org), but still needs a count to show in that list.
	ItemCount int `json:"item_count"`
}

func toTemplateResponse(t checklists.ChecklistTemplate, items []checklists.ChecklistTemplateItem) templateResponse {
	resp := templateResponse{
		ID: t.ID, OrganizationID: t.OrganizationID, RootUUID: t.RootUUID, Version: t.Version,
		IsCurrent: t.IsCurrent, Name: t.Name, Norm: t.Norm, IsMaster: t.IsMaster, IsArchived: t.IsArchived,
		ItemCount: t.ItemCount,
	}
	if items != nil {
		resp.ItemCount = len(items)
	}
	for _, i := range items {
		resp.Items = append(resp.Items, i.Concept)
	}
	return resp
}

type templateRequest struct {
	OrganizationID *string  `json:"organization_id"`
	Name           string   `json:"name"`
	Norm           string   `json:"norm"`
	Items          []string `json:"items"`
}

func (h *Handlers) createTemplate(w http.ResponseWriter, r *http.Request) {
	var req templateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	t, items, err := h.service.CreateTemplate(r.Context(), auth.UserIDFromContext(r.Context()), req.OrganizationID, req.Name, req.Norm, req.Items)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toTemplateResponse(t, items))
}

func (h *Handlers) getTemplate(w http.ResponseWriter, r *http.Request) {
	t, items, err := h.service.GetTemplate(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTemplateResponse(t, items))
}

func (h *Handlers) listTemplates(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListTemplates(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("orgId"))
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	out := make([]templateResponse, 0, len(list))
	for _, t := range list {
		out = append(out, toTemplateResponse(t, nil))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) updateTemplate(w http.ResponseWriter, r *http.Request) {
	var req templateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	t, items, err := h.service.UpdateTemplate(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.Name, req.Norm, req.Items)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTemplateResponse(t, items))
}

func (h *Handlers) archiveTemplate(w http.ResponseWriter, r *http.Request) {
	if err := h.service.ArchiveTemplate(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id")); err != nil {
		writeChecklistsError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type pricingRequest struct {
	PriceCents            int    `json:"price_cents"`
	StripePriceID         string `json:"stripe_price_id"`
	StripeProductID       string `json:"stripe_product_id"`
	CommercialDescription string `json:"commercial_description"`
}

func (h *Handlers) setTemplatePricing(w http.ResponseWriter, r *http.Request) {
	var req pricingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	t, err := h.service.SetTemplatePricing(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"),
		req.PriceCents, req.StripePriceID, req.StripeProductID, req.CommercialDescription)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTemplateResponse(t, nil))
}

// --- checklists ---

type checklistItemResponse struct {
	ID      string `json:"id"`
	Concept string `json:"concept"`
	Passes  *bool  `json:"passes"`
	Comment string `json:"comment,omitempty"`
}

type checklistResponse struct {
	ID                  string                  `json:"id"`
	ProjectID           string                  `json:"project_id"`
	ChecklistTemplateID string                  `json:"checklist_template_id"`
	Version             int                     `json:"version"`
	IsCurrent           bool                    `json:"is_current"`
	Location            string                  `json:"location,omitempty"`
	IsFinished          bool                    `json:"is_finished"`
	Items               []checklistItemResponse `json:"items,omitempty"`
	// ItemCount/CheckedCount/PassedCount are always right, whether or not
	// Items was filled in — see ChecklistTemplate.ItemCount's comment for
	// why the list endpoint needs this instead of len(Items). CheckedCount
	// counts items with Passes set either way (completion); PassedCount
	// counts only Passes == true (compliance) — a finished checklist can
	// have CheckedCount == ItemCount with PassedCount lower, so a client
	// showing one number for both would be showing the wrong one half the
	// time.
	ItemCount    int `json:"item_count"`
	CheckedCount int `json:"checked_count"`
	PassedCount  int `json:"passed_count"`
}

func toChecklistResponse(c checklists.Checklist, items []checklists.ChecklistItem) checklistResponse {
	resp := checklistResponse{
		ID: c.ID, ProjectID: c.ProjectID, ChecklistTemplateID: c.ChecklistTemplateID,
		Version: c.Version, IsCurrent: c.IsCurrent, Location: c.Location, IsFinished: c.IsFinished,
		ItemCount: c.ItemCount, CheckedCount: c.CheckedCount, PassedCount: c.PassedCount,
	}
	if items != nil {
		resp.ItemCount = len(items)
		resp.CheckedCount = 0
		resp.PassedCount = 0
		for _, i := range items {
			if i.Passes != nil {
				resp.CheckedCount++
			}
			if i.Passes != nil && *i.Passes {
				resp.PassedCount++
			}
		}
	}
	for _, i := range items {
		resp.Items = append(resp.Items, checklistItemResponse{ID: i.ID, Concept: i.Concept, Passes: i.Passes, Comment: i.Comment})
	}
	return resp
}

type createChecklistRequest struct {
	ChecklistTemplateID string `json:"checklist_template_id"`
	Location            string `json:"location"`
}

func (h *Handlers) createChecklist(w http.ResponseWriter, r *http.Request) {
	var req createChecklistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ChecklistTemplateID == "" {
		http.Error(w, "checklist_template_id is required", http.StatusBadRequest)
		return
	}
	c, items, err := h.service.CreateChecklist(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.ChecklistTemplateID, req.Location)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toChecklistResponse(c, items))
}

func (h *Handlers) listChecklists(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListChecklists(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	out := make([]checklistResponse, 0, len(list))
	for _, c := range list {
		out = append(out, toChecklistResponse(c, nil))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getChecklist(w http.ResponseWriter, r *http.Request) {
	c, items, err := h.service.GetChecklist(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("checklistId"))
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChecklistResponse(c, items))
}

func (h *Handlers) finishChecklist(w http.ResponseWriter, r *http.Request) {
	if err := h.service.FinishChecklist(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("checklistId")); err != nil {
		writeChecklistsError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createChecklistVersionRequest struct {
	Location string `json:"location"`
}

func (h *Handlers) createChecklistVersion(w http.ResponseWriter, r *http.Request) {
	var req createChecklistVersionRequest
	json.NewDecoder(r.Body).Decode(&req)
	c, items, err := h.service.CreateChecklistVersion(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("checklistId"), req.Location)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toChecklistResponse(c, items))
}

type fillChecklistItemRequest struct {
	Passes  *bool  `json:"passes"`
	Comment string `json:"comment"`
}

func (h *Handlers) fillChecklistItem(w http.ResponseWriter, r *http.Request) {
	var req fillChecklistItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	item, err := h.service.FillChecklistItem(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("checklistId"), r.PathValue("itemId"), req.Passes, req.Comment)
	if err != nil {
		writeChecklistsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, checklistItemResponse{ID: item.ID, Concept: item.Concept, Passes: item.Passes, Comment: item.Comment})
}

func writeChecklistsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, checklists.ErrTemplateNotFound),
		errors.Is(err, checklists.ErrChecklistNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, checklists.ErrNotAMember),
		errors.Is(err, checklists.ErrNotAnOrgMember),
		errors.Is(err, checklists.ErrPermissionDenied),
		errors.Is(err, checklists.ErrTemplateNotVisible):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, checklists.ErrTemplateNotCurrent),
		errors.Is(err, checklists.ErrChecklistNotCurrent),
		errors.Is(err, checklists.ErrChecklistFinished):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, checklists.ErrTemplateNotPurchased):
		http.Error(w, err.Error(), http.StatusPaymentRequired)
	default:
		http.Error(w, "operation failed", http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
