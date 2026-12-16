// Package http is the HTTP adapter for the projects module (ADR-0016): it
// translates requests into calls on projects.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/projects"
)

type Handlers struct {
	service *projects.Service
}

func NewHandlers(service *projects.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("POST /organizations/{orgId}/projects", requireAuth(http.HandlerFunc(h.createProject)))
	mux.Handle("GET /organizations/{orgId}/projects", requireAuth(http.HandlerFunc(h.listProjects)))
	mux.Handle("GET /projects/{id}", requireAuth(http.HandlerFunc(h.getProject)))
	mux.Handle("PATCH /projects/{id}", requireAuth(http.HandlerFunc(h.updateProject)))
	mux.Handle("DELETE /projects/{id}", requireAuth(http.HandlerFunc(h.deleteProject)))

	mux.Handle("POST /projects/{id}/progress", requireAuth(http.HandlerFunc(h.addProgressSnapshot)))
	mux.Handle("GET /projects/{id}/progress", requireAuth(http.HandlerFunc(h.listProgressSnapshots)))

	mux.Handle("POST /projects/{id}/organizations", requireAuth(http.HandlerFunc(h.linkOrganization)))
	mux.Handle("GET /projects/{id}/organizations", requireAuth(http.HandlerFunc(h.listOrganizationLinks)))
	mux.Handle("DELETE /projects/{id}/organizations/{linkId}", requireAuth(http.HandlerFunc(h.unlinkOrganization)))

	mux.Handle("GET /projects/{id}/roles/assignable", requireAuth(http.HandlerFunc(h.listAssignableRoles)))
	mux.Handle("GET /projects/{id}/members", requireAuth(http.HandlerFunc(h.listMemberships)))
	mux.Handle("POST /projects/{id}/members", requireAuth(http.HandlerFunc(h.addMembership)))
	mux.Handle("PATCH /projects/{id}/members/{userId}", requireAuth(http.HandlerFunc(h.updateMembershipRole)))
	mux.Handle("DELETE /projects/{id}/members/{userId}", requireAuth(http.HandlerFunc(h.removeMembership)))
}

// --- projects ---

type projectResponse struct {
	ID                 string     `json:"id"`
	OrganizationID     string     `json:"organization_id"`
	Name               string     `json:"name"`
	Latitude           *float64   `json:"latitude,omitempty"`
	Longitude          *float64   `json:"longitude,omitempty"`
	InvestmentAmount   *float64   `json:"investment_amount,omitempty"`
	SurfaceArea        *float64   `json:"surface_area,omitempty"`
	LocationRecordedAt *time.Time `json:"location_recorded_at,omitempty"`
	LocationRecordedBy *string    `json:"location_recorded_by,omitempty"`
	IsFinished         bool       `json:"is_finished"`
}

func toProjectResponse(p projects.Project) projectResponse {
	return projectResponse{
		ID: p.ID, OrganizationID: p.OrganizationID, Name: p.Name,
		Latitude: p.Latitude, Longitude: p.Longitude,
		InvestmentAmount: p.InvestmentAmount, SurfaceArea: p.SurfaceArea,
		LocationRecordedAt: p.LocationRecordedAt, LocationRecordedBy: p.LocationRecordedBy,
		IsFinished: p.IsFinished,
	}
}

type projectRequest struct {
	Name             string   `json:"name"`
	Address          any      `json:"address"`
	Latitude         *float64 `json:"latitude"`
	Longitude        *float64 `json:"longitude"`
	InvestmentAmount *float64 `json:"investment_amount"`
	SurfaceArea      *float64 `json:"surface_area"`
	IsFinished       bool     `json:"is_finished"`
}

func (req projectRequest) toProject() (projects.Project, error) {
	var addressJSON []byte
	if req.Address != nil {
		encoded, err := json.Marshal(req.Address)
		if err != nil {
			return projects.Project{}, err
		}
		addressJSON = encoded
	}
	return projects.Project{
		Name: req.Name, Address: addressJSON,
		Latitude: req.Latitude, Longitude: req.Longitude,
		InvestmentAmount: req.InvestmentAmount, SurfaceArea: req.SurfaceArea,
		IsFinished: req.IsFinished,
	}, nil
}

func (h *Handlers) createProject(w http.ResponseWriter, r *http.Request) {
	var req projectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	p, err := req.toProject()
	if err != nil {
		http.Error(w, "invalid address", http.StatusBadRequest)
		return
	}

	created, err := h.service.CreateProject(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("orgId"), p)
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toProjectResponse(created))
}

func (h *Handlers) listProjects(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListProjects(r.Context(), r.PathValue("orgId"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	out := make([]projectResponse, 0, len(list))
	for _, p := range list {
		out = append(out, toProjectResponse(p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getProject(w http.ResponseWriter, r *http.Request) {
	p, err := h.service.GetProject(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(p))
}

func (h *Handlers) updateProject(w http.ResponseWriter, r *http.Request) {
	var req projectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	p, err := req.toProject()
	if err != nil {
		http.Error(w, "invalid address", http.StatusBadRequest)
		return
	}

	updated, err := h.service.UpdateProject(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), p)
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(updated))
}

func (h *Handlers) deleteProject(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteProject(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id")); err != nil {
		writeProjectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- progress snapshots ---

type progressSnapshotRequest struct {
	RecordedOn string `json:"recorded_on"`
	Percent    int    `json:"percent"`
}

type progressSnapshotResponse struct {
	ID         string `json:"id"`
	RecordedOn string `json:"recorded_on"`
	Percent    int    `json:"percent"`
}

func (h *Handlers) addProgressSnapshot(w http.ResponseWriter, r *http.Request) {
	var req progressSnapshotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	recordedOn, err := time.Parse("2006-01-02", req.RecordedOn)
	if err != nil {
		http.Error(w, "recorded_on must be YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	if req.Percent < 0 || req.Percent > 100 {
		http.Error(w, "percent must be between 0 and 100", http.StatusBadRequest)
		return
	}

	snapshot, err := h.service.AddProgressSnapshot(r.Context(), auth.UserIDFromContext(r.Context()), projects.ProgressSnapshot{
		ProjectID: r.PathValue("id"), RecordedOn: recordedOn, Percent: req.Percent,
	})
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, progressSnapshotResponse{
		ID: snapshot.ID, RecordedOn: snapshot.RecordedOn.Format("2006-01-02"), Percent: snapshot.Percent,
	})
}

func (h *Handlers) listProgressSnapshots(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListProgressSnapshots(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	out := make([]progressSnapshotResponse, 0, len(list))
	for _, s := range list {
		out = append(out, progressSnapshotResponse{ID: s.ID, RecordedOn: s.RecordedOn.Format("2006-01-02"), Percent: s.Percent})
	}
	writeJSON(w, http.StatusOK, out)
}

// --- organization links ---

type linkOrganizationRequest struct {
	OrganizationID   string `json:"organization_id"`
	OrganizationType string `json:"organization_type"`
	CeilingRoleID    string `json:"ceiling_role_id"`
}

type organizationLinkResponse struct {
	ID               string `json:"id"`
	OrganizationID   string `json:"organization_id"`
	OrganizationType string `json:"organization_type"`
	CeilingRoleID    string `json:"ceiling_role_id"`
	IsActive         bool   `json:"is_active"`
}

func toLinkResponse(l projects.OrganizationLink) organizationLinkResponse {
	return organizationLinkResponse{ID: l.ID, OrganizationID: l.OrganizationID, OrganizationType: l.OrganizationType, CeilingRoleID: l.CeilingRoleID, IsActive: l.IsActive}
}

func (h *Handlers) linkOrganization(w http.ResponseWriter, r *http.Request) {
	var req linkOrganizationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.OrganizationID == "" || req.CeilingRoleID == "" {
		http.Error(w, "organization_id and ceiling_role_id are required", http.StatusBadRequest)
		return
	}

	link, err := h.service.LinkOrganization(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.OrganizationID, req.OrganizationType, req.CeilingRoleID)
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toLinkResponse(link))
}

func (h *Handlers) listOrganizationLinks(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListOrganizationLinks(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	out := make([]organizationLinkResponse, 0, len(list))
	for _, l := range list {
		out = append(out, toLinkResponse(l))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) unlinkOrganization(w http.ResponseWriter, r *http.Request) {
	err := h.service.UnlinkOrganization(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("linkId"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- memberships ---

type assignableRoleResponse struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	IsSystem       bool     `json:"is_system"`
	IsOwner        bool     `json:"is_owner"`
	PermissionKeys []string `json:"permission_keys"`
}

func (h *Handlers) listAssignableRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := h.service.ListAssignableRoles(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	out := make([]assignableRoleResponse, 0, len(roles))
	for _, role := range roles {
		out = append(out, assignableRoleResponse{
			ID: role.ID, Name: role.Name, IsSystem: role.IsSystem, IsOwner: role.IsOwner, PermissionKeys: role.PermissionKeys,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type membershipResponse struct {
	UserID         string `json:"user_id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	OrganizationID string `json:"organization_id"`
	RoleID         string `json:"role_id"`
	RoleName       string `json:"role_name"`
	IsActive       bool   `json:"is_active"`
}

func toMembershipResponse(m projects.Membership) membershipResponse {
	return membershipResponse{
		UserID: m.UserID, Email: m.UserEmail, Name: m.UserName,
		OrganizationID: m.OrganizationID, RoleID: m.RoleID, RoleName: m.RoleName, IsActive: m.IsActive,
	}
}

func (h *Handlers) listMemberships(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListMemberships(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	out := make([]membershipResponse, 0, len(list))
	for _, m := range list {
		out = append(out, toMembershipResponse(m))
	}
	writeJSON(w, http.StatusOK, out)
}

type addMembershipRequest struct {
	UserID         string `json:"user_id"`
	OrganizationID string `json:"organization_id"`
	RoleID         string `json:"role_id"`
}

func (h *Handlers) addMembership(w http.ResponseWriter, r *http.Request) {
	var req addMembershipRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserID == "" || req.OrganizationID == "" || req.RoleID == "" {
		http.Error(w, "user_id, organization_id, and role_id are required", http.StatusBadRequest)
		return
	}

	m, err := h.service.AddMembership(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.UserID, req.OrganizationID, req.RoleID)
	if err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMembershipResponse(m))
}

type updateMembershipRoleRequest struct {
	RoleID string `json:"role_id"`
}

func (h *Handlers) updateMembershipRole(w http.ResponseWriter, r *http.Request) {
	var req updateMembershipRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RoleID == "" {
		http.Error(w, "role_id is required", http.StatusBadRequest)
		return
	}

	err := h.service.UpdateMembershipRole(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("userId"), req.RoleID)
	if err != nil {
		writeProjectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) removeMembership(w http.ResponseWriter, r *http.Request) {
	err := h.service.RemoveMembership(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), r.PathValue("userId"))
	if err != nil {
		writeProjectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeProjectError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrProjectNotFound),
		errors.Is(err, projects.ErrOrganizationLinkNotFound),
		errors.Is(err, projects.ErrMembershipNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, projects.ErrNotAMember),
		errors.Is(err, projects.ErrPermissionDenied),
		errors.Is(err, projects.ErrCannotLinkOwningOrganization),
		errors.Is(err, projects.ErrRoleExceedsCeiling):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, projects.ErrAlreadyLinked),
		errors.Is(err, projects.ErrAlreadyMember):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, projects.ErrInvalidRoleOrScope):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Error(w, "operation failed", http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
