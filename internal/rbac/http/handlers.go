// Package http is the HTTP adapter for the rbac module (ADR-0016): it
// exposes an organization's custom-role management (plan.md Phase 3) and
// contains no business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/rbac"
)

type Handlers struct {
	service *rbac.Service
}

func NewHandlers(service *rbac.Service) *Handlers {
	return &Handlers{service: service}
}

// Register wires this module's routes onto the shared mux, all guarded by
// requireAuth: managing roles always requires an authenticated caller, and
// the handlers themselves check the 'role.manage' permission.
func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("GET /permissions", requireAuth(http.HandlerFunc(h.listPermissions)))
	mux.Handle("GET /organizations/{orgId}/permissions/mine", requireAuth(http.HandlerFunc(h.listMyOrgPermissions)))
	mux.Handle("GET /projects/{projectId}/permissions/mine", requireAuth(http.HandlerFunc(h.listMyProjectPermissions)))
	mux.Handle("GET /organizations/{orgId}/roles", requireAuth(http.HandlerFunc(h.listRoles)))
	mux.Handle("GET /organizations/{orgId}/roles/assignable", requireAuth(http.HandlerFunc(h.listAssignableRoles)))
	mux.Handle("POST /organizations/{orgId}/roles", requireAuth(http.HandlerFunc(h.createRole)))
	mux.Handle("PATCH /organizations/{orgId}/roles/{roleId}", requireAuth(http.HandlerFunc(h.updateRole)))
	mux.Handle("DELETE /organizations/{orgId}/roles/{roleId}", requireAuth(http.HandlerFunc(h.deleteRole)))
}

type roleResponse struct {
	ID             string   `json:"id"`
	Scope          string   `json:"scope"`
	Name           string   `json:"name"`
	IsSystem       bool     `json:"is_system"`
	PermissionKeys []string `json:"permission_keys"`
}

func toRoleResponse(r rbac.Role) roleResponse {
	return roleResponse{
		ID:             r.ID,
		Scope:          string(r.Scope),
		Name:           r.Name,
		IsSystem:       r.IsSystem,
		PermissionKeys: r.PermissionKeys,
	}
}

type permissionResponse struct {
	Key         string `json:"key"`
	Scope       string `json:"scope"`
	Description string `json:"description"`
}

func (h *Handlers) listPermissions(w http.ResponseWriter, r *http.Request) {
	permissions, err := h.service.ListPermissions(r.Context())
	if err != nil {
		http.Error(w, "listing permissions failed", http.StatusInternalServerError)
		return
	}

	out := make([]permissionResponse, 0, len(permissions))
	for _, p := range permissions {
		out = append(out, permissionResponse{Key: p.Key, Scope: string(p.Scope), Description: p.Description})
	}
	writeJSON(w, http.StatusOK, out)
}

// listMyOrgPermissions and listMyProjectPermissions back a client's own
// "what can I do here" check — self-information, so unlike every other
// handler in this module they need no permission check of their own
// beyond requireAuth: a caller can always ask what they themselves are
// allowed to do. A non-member gets an empty list, not an error; whether
// they may even be on the page asking is a different module's job
// (organizations.Service.GetOrganization / projects.Service.GetProject).
func (h *Handlers) listMyOrgPermissions(w http.ResponseWriter, r *http.Request) {
	keys, err := h.service.ListMyOrgPermissions(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("orgId"))
	if err != nil {
		http.Error(w, "listing permissions failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"permissions": keys})
}

func (h *Handlers) listMyProjectPermissions(w http.ResponseWriter, r *http.Request) {
	keys, err := h.service.ListMyProjectPermissions(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("projectId"))
	if err != nil {
		http.Error(w, "listing permissions failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"permissions": keys})
}

func (h *Handlers) listRoles(w http.ResponseWriter, r *http.Request) {
	orgID := r.PathValue("orgId")

	allowed, err := h.service.CheckOrgPermission(r.Context(), auth.UserIDFromContext(r.Context()), orgID, "role.manage")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	roles, err := h.service.ListCustomRoles(r.Context(), orgID)
	if err != nil {
		http.Error(w, "listing roles failed", http.StatusInternalServerError)
		return
	}

	out := make([]roleResponse, 0, len(roles))
	for _, role := range roles {
		out = append(out, toRoleResponse(role))
	}
	writeJSON(w, http.StatusOK, out)
}

// listAssignableRoles backs a role picker for assigning a member's role —
// unlike listRoles (gated on 'role.manage', for role management), this is
// reachable by anyone who can actually assign a role at that scope:
// 'member.invite' for an organization membership (organizations.Service
// reuses it the same way for UpdateMemberRole), or 'role.manage' itself.
// scope is a required query param ("organization" or "project"); project
// memberships through a linked organization are handled by the projects
// module's own /projects/{id}/roles/assignable, scoped to the project's
// owning organization and gated on 'project.manage_team' instead.
func (h *Handlers) listAssignableRoles(w http.ResponseWriter, r *http.Request) {
	orgID := r.PathValue("orgId")
	scope := rbac.Scope(r.URL.Query().Get("scope"))
	if scope != rbac.ScopeOrganization && scope != rbac.ScopeProject {
		http.Error(w, "scope must be organization or project", http.StatusBadRequest)
		return
	}

	userID := auth.UserIDFromContext(r.Context())
	canManageRoles, err := h.service.CheckOrgPermission(r.Context(), userID, orgID, "role.manage")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	canInviteMembers, err := h.service.CheckOrgPermission(r.Context(), userID, orgID, "member.invite")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	if !canManageRoles && !canInviteMembers {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	roles, err := h.service.ListAssignableRoles(r.Context(), orgID, scope)
	if err != nil {
		http.Error(w, "listing roles failed", http.StatusInternalServerError)
		return
	}

	out := make([]roleResponse, 0, len(roles))
	for _, role := range roles {
		out = append(out, toRoleResponse(role))
	}
	writeJSON(w, http.StatusOK, out)
}

type createRoleRequest struct {
	Scope          string   `json:"scope"`
	Name           string   `json:"name"`
	PermissionKeys []string `json:"permission_keys"`
}

func (h *Handlers) createRole(w http.ResponseWriter, r *http.Request) {
	orgID := r.PathValue("orgId")
	userID := auth.UserIDFromContext(r.Context())

	allowed, err := h.service.CheckOrgPermission(r.Context(), userID, orgID, "role.manage")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req createRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name and scope are required", http.StatusBadRequest)
		return
	}
	if req.Scope != string(rbac.ScopeOrganization) && req.Scope != string(rbac.ScopeProject) {
		http.Error(w, "scope must be 'organization' or 'project'", http.StatusBadRequest)
		return
	}

	role, err := h.service.CreateCustomRole(r.Context(), orgID, rbac.Scope(req.Scope), req.Name, req.PermissionKeys)
	if err != nil {
		if errors.Is(err, rbac.ErrUnknownPermissionKey) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "creating role failed", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, toRoleResponse(role))
}

type updateRoleRequest struct {
	Name           string   `json:"name"`
	PermissionKeys []string `json:"permission_keys"`
}

func (h *Handlers) updateRole(w http.ResponseWriter, r *http.Request) {
	orgID := r.PathValue("orgId")
	roleID := r.PathValue("roleId")
	userID := auth.UserIDFromContext(r.Context())

	allowed, err := h.service.CheckOrgPermission(r.Context(), userID, orgID, "role.manage")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req updateRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	role, err := h.service.UpdateCustomRole(r.Context(), orgID, roleID, req.Name, req.PermissionKeys)
	if err != nil {
		writeRoleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, toRoleResponse(role))
}

func (h *Handlers) deleteRole(w http.ResponseWriter, r *http.Request) {
	orgID := r.PathValue("orgId")
	roleID := r.PathValue("roleId")
	userID := auth.UserIDFromContext(r.Context())

	allowed, err := h.service.CheckOrgPermission(r.Context(), userID, orgID, "role.manage")
	if err != nil {
		http.Error(w, "checking permission failed", http.StatusInternalServerError)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if err := h.service.DeleteCustomRole(r.Context(), orgID, roleID); err != nil {
		writeRoleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writeRoleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rbac.ErrRoleNotFound):
		http.Error(w, "role not found", http.StatusNotFound)
	case errors.Is(err, rbac.ErrSystemRoleImmutable):
		http.Error(w, "system roles cannot be edited or deleted", http.StatusForbidden)
	case errors.Is(err, rbac.ErrRoleBelongsToAnotherOrg):
		http.Error(w, "role belongs to another organization", http.StatusForbidden)
	case errors.Is(err, rbac.ErrRoleInUse):
		http.Error(w, "role is still assigned to a membership", http.StatusConflict)
	case errors.Is(err, rbac.ErrUnknownPermissionKey):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Error(w, "role operation failed", http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
