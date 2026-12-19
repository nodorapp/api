// Package http is the HTTP adapter for the organizations module
// (ADR-0016): it translates requests into calls on organizations.Service
// and contains no business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nodorapp/api/internal/organizations"
	"github.com/nodorapp/api/internal/platform/auth"
)

type Handlers struct {
	service *organizations.Service
}

func NewHandlers(service *organizations.Service) *Handlers {
	return &Handlers{service: service}
}

// Register wires this module's routes onto the shared mux. Every route
// requires an authenticated caller; organizations.Service itself enforces
// which permission each mutating action additionally needs.
func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("GET /me", requireAuth(http.HandlerFunc(h.getMyProfile)))
	mux.Handle("PATCH /me", requireAuth(http.HandlerFunc(h.updateMyProfile)))
	mux.Handle("DELETE /me", requireAuth(http.HandlerFunc(h.deleteMyAccount)))

	mux.Handle("POST /organizations", requireAuth(http.HandlerFunc(h.createOrganization)))
	mux.Handle("GET /organizations", requireAuth(http.HandlerFunc(h.listMyOrganizations)))
	mux.Handle("GET /organizations/{id}", requireAuth(http.HandlerFunc(h.getOrganization)))
	mux.Handle("PATCH /organizations/{id}", requireAuth(http.HandlerFunc(h.updateOrganization)))
	mux.Handle("DELETE /organizations/{id}", requireAuth(http.HandlerFunc(h.deleteOrganization)))

	mux.Handle("GET /organizations/{id}/members", requireAuth(http.HandlerFunc(h.listMembers)))
	mux.Handle("PATCH /organizations/{id}/members/{userId}", requireAuth(http.HandlerFunc(h.updateMemberRole)))
	mux.Handle("DELETE /organizations/{id}/members/{userId}", requireAuth(http.HandlerFunc(h.removeMember)))

	mux.Handle("POST /organizations/{id}/invites", requireAuth(http.HandlerFunc(h.createInvite)))
	mux.Handle("GET /organizations/{id}/invites", requireAuth(http.HandlerFunc(h.listInvites)))
	mux.Handle("DELETE /organizations/{id}/invites/{inviteId}", requireAuth(http.HandlerFunc(h.revokeInvite)))
	mux.Handle("POST /invites/accept", requireAuth(http.HandlerFunc(h.acceptInvite)))

	mux.Handle("GET /platform-admins", requireAuth(http.HandlerFunc(h.listPlatformAdmins)))
	mux.Handle("POST /platform-admins", requireAuth(http.HandlerFunc(h.addPlatformAdmin)))
	mux.Handle("DELETE /platform-admins/{userId}", requireAuth(http.HandlerFunc(h.removePlatformAdmin)))
}

// --- profile ---

type profileResponse struct {
	ID                    string `json:"id"`
	Email                 string `json:"email"`
	DisplayName           string `json:"display_name"`
	Phone                 string `json:"phone"`
	AvatarURL             string `json:"avatar_url"`
	CurrentOrganizationID string `json:"current_organization_id"`
	Timezone              string `json:"timezone"`
	IsPlatformAdmin       bool   `json:"is_platform_admin"`
}

func toProfileResponse(p organizations.UserProfile) profileResponse {
	return profileResponse{
		ID:                    p.ID,
		Email:                 p.Email,
		DisplayName:           p.DisplayName,
		Phone:                 p.Phone,
		AvatarURL:             p.AvatarURL,
		CurrentOrganizationID: p.CurrentOrganizationID,
		Timezone:              p.Timezone,
		IsPlatformAdmin:       p.IsPlatformAdmin,
	}
}

func (h *Handlers) getMyProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := h.service.GetMyProfile(r.Context(), auth.UserIDFromContext(r.Context()))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toProfileResponse(profile))
}

type updateProfileRequest struct {
	DisplayName           string `json:"display_name"`
	Phone                 string `json:"phone"`
	AvatarURL             string `json:"avatar_url"`
	CurrentOrganizationID string `json:"current_organization_id"`
	Timezone              string `json:"timezone"`
}

func (h *Handlers) updateMyProfile(w http.ResponseWriter, r *http.Request) {
	var req updateProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DisplayName == "" {
		http.Error(w, "display_name is required", http.StatusBadRequest)
		return
	}

	profile, err := h.service.UpdateMyProfile(
		r.Context(),
		auth.UserIDFromContext(r.Context()),
		req.DisplayName,
		req.Phone,
		req.AvatarURL,
		req.CurrentOrganizationID,
		req.Timezone,
	)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toProfileResponse(profile))
}

// blockingOrganization is the on-the-wire shape of one organization
// named by a 409 response to DELETE /me (ADR-0042).
type blockingOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// accountDeletionBlockedResponse's Message is a human-readable sentence
// naming every blocking organization, in the same "message" field the
// rest of this API's JSON error bodies use (e.g. tickets/http) — so a
// client that only reads AppFailure's generic server message (like
// apps/console's apiFetch today) still shows something useful.
// Organizations is the same information structured, for a client that
// wants to do more than show one string (e.g. link to each one).
type accountDeletionBlockedResponse struct {
	Message       string                 `json:"message"`
	Organizations []blockingOrganization `json:"organizations"`
}

// deleteMyAccount starts ADR-0042's account-deletion flow: immediate
// soft-delete plus a logout everywhere, with a 30-day grace period
// during which signing back in cancels it. See organizations.Service.
// DeleteMyAccount's own doc comment for the full flow, including why
// memberships and organizations aren't touched until later.
func (h *Handlers) deleteMyAccount(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteMyAccount(r.Context(), auth.UserIDFromContext(r.Context()))
	if err != nil {
		var blocked *organizations.AccountDeletionBlockedError
		if errors.As(err, &blocked) {
			orgs := make([]blockingOrganization, len(blocked.Organizations))
			names := make([]string, len(blocked.Organizations))
			for i, org := range blocked.Organizations {
				orgs[i] = blockingOrganization{ID: org.OrganizationID, Name: org.Name}
				names[i] = org.Name
			}
			writeJSON(w, http.StatusConflict, accountDeletionBlockedResponse{
				Message:       "You're the owner of " + strings.Join(names, ", ") + ", which still has other members. Transfer ownership, remove its members, or delete it first.",
				Organizations: orgs,
			})
			return
		}
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- organizations ---

// organizationSettings is the on-the-wire shape of an organization's
// settings column. The domain layer keeps Settings as an opaque []byte
// (ADR-0016, same as projects.Project's Address) — this struct is what
// that []byte actually contains, defined here because this is the one
// place that needs to. Every field is optional: the zero value means
// "use the product default", not "explicitly set to empty".
type organizationSettings struct {
	LogoURL         string `json:"logo_url,omitempty"`
	AccentColor     string `json:"accent_color,omitempty"`
	DefaultTimezone string `json:"default_timezone,omitempty"`
	DefaultLanguage string `json:"default_language,omitempty"`
}

// decodeSettings returns nil when raw is empty or holds no actual
// settings (the "{}" an organization starts with, or invalid JSON some
// other writer left behind) — callers use nil to mean "nothing set".
func decodeSettings(raw []byte) *organizationSettings {
	if len(raw) == 0 {
		return nil
	}
	var s organizationSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	if s == (organizationSettings{}) {
		return nil
	}
	return &s
}

type organizationResponse struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	TaxID    string                `json:"tax_id"`
	Settings *organizationSettings `json:"settings,omitempty"`
}

func toOrgResponse(o organizations.Organization) organizationResponse {
	return organizationResponse{ID: o.ID, Name: o.Name, TaxID: o.TaxID, Settings: decodeSettings(o.Settings)}
}

type createOrganizationRequest struct {
	Name  string `json:"name"`
	TaxID string `json:"tax_id"`
}

// updateOrganizationRequest's Settings always replaces the stored object
// whole — there's no partial-field PATCH semantics for it (same as name/
// tax_id on this same endpoint), so the client is expected to send back
// its current settings merged with whatever it changed, not a sparse
// diff. A missing/omitted field clears to "{}", not "leave untouched".
type updateOrganizationRequest struct {
	Name     string               `json:"name"`
	TaxID    string               `json:"tax_id"`
	Settings organizationSettings `json:"settings"`
}

func (h *Handlers) createOrganization(w http.ResponseWriter, r *http.Request) {
	var req createOrganizationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	org, err := h.service.CreateOrganization(r.Context(), auth.UserIDFromContext(r.Context()), req.Name, req.TaxID)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toOrgResponse(org))
}

func (h *Handlers) listMyOrganizations(w http.ResponseWriter, r *http.Request) {
	orgs, err := h.service.ListMyOrganizations(r.Context(), auth.UserIDFromContext(r.Context()))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	out := make([]organizationResponse, 0, len(orgs))
	for _, o := range orgs {
		out = append(out, toOrgResponse(o))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getOrganization(w http.ResponseWriter, r *http.Request) {
	org, err := h.service.GetOrganization(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrgResponse(org))
}

func (h *Handlers) updateOrganization(w http.ResponseWriter, r *http.Request) {
	var req updateOrganizationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	settings, err := json.Marshal(req.Settings)
	if err != nil {
		http.Error(w, "invalid settings", http.StatusBadRequest)
		return
	}

	org, err := h.service.UpdateOrganization(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.Name, req.TaxID, settings)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrgResponse(org))
}

func (h *Handlers) deleteOrganization(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteOrganization(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- members ---

type memberResponse struct {
	UserID    string `json:"user_id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	RoleID    string `json:"role_id"`
	RoleName  string `json:"role_name"`
	IsOwner   bool   `json:"is_owner"`
	CreatedAt string `json:"created_at"`
}

func toMemberResponse(m organizations.Membership) memberResponse {
	return memberResponse{
		UserID:    m.UserID,
		Email:     m.UserEmail,
		Name:      m.UserName,
		RoleID:    m.RoleID,
		RoleName:  m.RoleName,
		IsOwner:   m.IsOwner,
		CreatedAt: m.CreatedAt.Format(time.RFC3339),
	}
}

func (h *Handlers) listMembers(w http.ResponseWriter, r *http.Request) {
	members, err := h.service.ListMembers(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	out := make([]memberResponse, 0, len(members))
	for _, m := range members {
		out = append(out, toMemberResponse(m))
	}
	writeJSON(w, http.StatusOK, out)
}

// roleRequest names a role either by a custom role's id or a system role's
// well-known name (e.g. "admin"); exactly one is expected.
type roleRequest struct {
	RoleID   string `json:"role_id"`
	RoleName string `json:"role_name"`
}

func (h *Handlers) resolveOrgRoleID(r *http.Request, req roleRequest) (string, error) {
	if req.RoleID != "" {
		return req.RoleID, nil
	}
	if req.RoleName != "" {
		return h.service.FindSystemRoleID(r.Context(), "organization", req.RoleName)
	}
	return "", errMissingRole
}

var errMissingRole = errors.New("role_id or role_name is required")

func (h *Handlers) updateMemberRole(w http.ResponseWriter, r *http.Request) {
	var req roleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	roleID, err := h.resolveOrgRoleID(r, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = h.service.UpdateMemberRole(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("userId"), roleID)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) removeMember(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemoveMember(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("userId"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- invites ---

type inviteResponse struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	RoleID     string `json:"role_id"`
	Token      string `json:"token"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	AcceptedAt string `json:"accepted_at,omitempty"`
}

func toInviteResponse(inv organizations.Invite) inviteResponse {
	out := inviteResponse{
		ID:        inv.ID,
		Email:     inv.Email,
		RoleID:    inv.RoleID,
		Token:     inv.Token,
		CreatedAt: inv.CreatedAt.Format(time.RFC3339),
		ExpiresAt: inv.ExpiresAt.Format(time.RFC3339),
	}
	if inv.AcceptedAt != nil {
		out.AcceptedAt = inv.AcceptedAt.Format(time.RFC3339)
	}
	return out
}

type projectScopeRequest struct {
	ProjectID string `json:"project_id"`
	RoleID    string `json:"role_id"`
}

type createInviteRequest struct {
	Email         string                `json:"email"`
	RoleID        string                `json:"role_id"`
	RoleName      string                `json:"role_name"`
	ProjectScopes []projectScopeRequest `json:"project_scopes"`
}

func (h *Handlers) createInvite(w http.ResponseWriter, r *http.Request) {
	var req createInviteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Email == "" {
		http.Error(w, "email is required", http.StatusBadRequest)
		return
	}
	roleID, err := h.resolveOrgRoleID(r, roleRequest{RoleID: req.RoleID, RoleName: req.RoleName})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	scopes := make([]organizations.ProjectScope, 0, len(req.ProjectScopes))
	for _, s := range req.ProjectScopes {
		if s.ProjectID == "" || s.RoleID == "" {
			http.Error(w, "each project_scopes entry needs project_id and role_id", http.StatusBadRequest)
			return
		}
		scopes = append(scopes, organizations.ProjectScope{ProjectID: s.ProjectID, RoleID: s.RoleID})
	}

	invite, err := h.service.CreateInvite(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.Email, roleID, scopes)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toInviteResponse(invite))
}

func (h *Handlers) listInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := h.service.ListPendingInvites(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	out := make([]inviteResponse, 0, len(invites))
	for _, inv := range invites {
		out = append(out, toInviteResponse(inv))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) revokeInvite(w http.ResponseWriter, r *http.Request) {
	err := h.service.RevokeInvite(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("inviteId"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type acceptInviteRequest struct {
	Token string `json:"token"`
}

func (h *Handlers) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var req acceptInviteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		http.Error(w, "token is required", http.StatusBadRequest)
		return
	}

	userID := auth.UserIDFromContext(r.Context())
	profile, err := h.service.GetMyProfile(r.Context(), userID)
	if err != nil {
		writeOrgError(w, err)
		return
	}

	org, err := h.service.AcceptInvite(r.Context(), userID, profile.Email, req.Token)
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrgResponse(org))
}

// --- platform admins ---

func (h *Handlers) listPlatformAdmins(w http.ResponseWriter, r *http.Request) {
	admins, err := h.service.ListPlatformAdmins(r.Context(), auth.UserIDFromContext(r.Context()))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, admins)
}

type platformAdminRequest struct {
	UserID string `json:"user_id"`
}

func (h *Handlers) addPlatformAdmin(w http.ResponseWriter, r *http.Request) {
	var req platformAdminRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserID == "" {
		http.Error(w, "user_id is required", http.StatusBadRequest)
		return
	}

	if err := h.service.AddPlatformAdmin(r.Context(), auth.UserIDFromContext(r.Context()), req.UserID); err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) removePlatformAdmin(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemovePlatformAdmin(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("userId"))
	if err != nil {
		writeOrgError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeOrgError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, organizations.ErrOrganizationNotFound),
		errors.Is(err, organizations.ErrUserNotFound),
		errors.Is(err, organizations.ErrMemberNotFound),
		errors.Is(err, organizations.ErrInviteNotFound),
		errors.Is(err, organizations.ErrSystemRoleNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, organizations.ErrNotAMember),
		errors.Is(err, organizations.ErrPermissionDenied),
		errors.Is(err, organizations.ErrNotPlatformAdmin),
		errors.Is(err, organizations.ErrCannotRemoveOwner),
		errors.Is(err, organizations.ErrCannotRemoveLastPlatformAdmin):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, organizations.ErrInviteExpired),
		errors.Is(err, organizations.ErrInviteAlreadyAccepted),
		errors.Is(err, organizations.ErrInviteEmailMismatch),
		errors.Is(err, organizations.ErrAlreadyMember):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "operation failed", http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
