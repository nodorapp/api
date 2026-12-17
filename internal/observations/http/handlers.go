// Package http is the HTTP adapter for the observations module
// (ADR-0016): it translates requests into calls on observations.Service
// and contains no business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nodorapp/api/internal/observations"
	"github.com/nodorapp/api/internal/platform/auth"
)

type Handlers struct {
	service *observations.Service
}

func NewHandlers(service *observations.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("POST /projects/{id}/observations", requireAuth(http.HandlerFunc(h.createObservation)))
	mux.Handle("GET /projects/{id}/observations", requireAuth(http.HandlerFunc(h.listObservations)))
	mux.Handle("GET /observations/{obsId}", requireAuth(http.HandlerFunc(h.getObservation)))
	mux.Handle("PATCH /observations/{obsId}", requireAuth(http.HandlerFunc(h.updateObservation)))
	mux.Handle("DELETE /observations/{obsId}", requireAuth(http.HandlerFunc(h.hideObservation)))

	mux.Handle("POST /observations/{obsId}/media", requireAuth(http.HandlerFunc(h.requestObservationMedia)))
	mux.Handle("GET /observations/{obsId}/media", requireAuth(http.HandlerFunc(h.listObservationMedia)))
	mux.Handle("POST /media/{mediaId}/confirm", requireAuth(http.HandlerFunc(h.confirmObservationMedia)))
	mux.Handle("GET /media/{mediaId}/download-url", requireAuth(http.HandlerFunc(h.downloadURL)))

	mux.Handle("POST /projects/{id}/documents", requireAuth(http.HandlerFunc(h.createDocument)))
	mux.Handle("GET /projects/{id}/documents", requireAuth(http.HandlerFunc(h.listDocuments)))
	mux.Handle("GET /documents/{docId}", requireAuth(http.HandlerFunc(h.getDocument)))
	mux.Handle("POST /documents/{docId}/confirm", requireAuth(http.HandlerFunc(h.confirmDocumentUpload)))

	mux.Handle("GET /organizations/{orgId}/observation-classifications", requireAuth(http.HandlerFunc(h.listClassifications)))
	mux.Handle("POST /observation-classifications", requireAuth(http.HandlerFunc(h.createClassification)))
	mux.Handle("DELETE /observation-classifications/{classificationId}", requireAuth(http.HandlerFunc(h.deleteClassification)))
}

// --- observations ---

type observationResponse struct {
	ID               string    `json:"id"`
	ProjectID        string    `json:"project_id"`
	SequenceNumber   int       `json:"sequence_number"`
	Kind             string    `json:"kind"`
	Comment          string    `json:"comment,omitempty"`
	ClassificationID *string   `json:"classification_id,omitempty"`
	Latitude         *float64  `json:"latitude,omitempty"`
	Longitude        *float64  `json:"longitude,omitempty"`
	Status           string    `json:"status"`
	IsHidden         bool      `json:"is_hidden"`
	CreatedFrom      string    `json:"created_from"`
	CreatedBy        string    `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
}

func toObservationResponse(o observations.Observation) observationResponse {
	return observationResponse{
		ID: o.ID, ProjectID: o.ProjectID, SequenceNumber: o.SequenceNumber, Kind: o.Kind,
		Comment: o.Comment, ClassificationID: o.ClassificationID,
		Latitude: o.Latitude, Longitude: o.Longitude, Status: o.Status, IsHidden: o.IsHidden,
		CreatedFrom: o.CreatedFrom, CreatedBy: o.CreatedBy, CreatedAt: o.CreatedAt,
	}
}

type observationRequest struct {
	Kind             string   `json:"kind"`
	Comment          string   `json:"comment"`
	ClassificationID *string  `json:"classification_id"`
	Latitude         *float64 `json:"latitude"`
	Longitude        *float64 `json:"longitude"`
	// CreatedFrom is read only by createObservation, never updateObservation
	// (see Service.UpdateObservation's comment on why) — should be "mobile"
	// or "web"; an empty value defaults to "mobile".
	CreatedFrom string `json:"created_from"`
}

func (h *Handlers) createObservation(w http.ResponseWriter, r *http.Request) {
	var req observationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	kind := req.Kind
	if kind == "" {
		kind = observations.KindPhotoReport
	}

	created, err := h.service.CreateObservation(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"),
		kind, req.Comment, req.ClassificationID, req.Latitude, req.Longitude, req.CreatedFrom)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toObservationResponse(created))
}

func (h *Handlers) listObservations(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListObservations(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	out := make([]observationResponse, 0, len(list))
	for _, o := range list {
		out = append(out, toObservationResponse(o))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getObservation(w http.ResponseWriter, r *http.Request) {
	o, err := h.service.GetObservation(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("obsId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toObservationResponse(o))
}

func (h *Handlers) updateObservation(w http.ResponseWriter, r *http.Request) {
	var req observationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	status := observations.StatusOpen
	updated, err := h.service.UpdateObservation(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("obsId"),
		req.Comment, status, req.ClassificationID, req.Latitude, req.Longitude)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toObservationResponse(updated))
}

func (h *Handlers) hideObservation(w http.ResponseWriter, r *http.Request) {
	if err := h.service.HideObservation(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("obsId")); err != nil {
		writeObservationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- observation media ---

type mediaAssetResponse struct {
	ID        string `json:"id"`
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	Status    string `json:"status"`
	UploadURL string `json:"upload_url,omitempty"`
}

func toMediaAssetResponse(m observations.MediaAsset, uploadURL string) mediaAssetResponse {
	return mediaAssetResponse{
		ID: m.ID, OwnerType: m.OwnerType, OwnerID: m.OwnerID,
		MimeType: m.MimeType, SizeBytes: m.SizeBytes, Status: m.Status, UploadURL: uploadURL,
	}
}

type requestMediaRequest struct {
	MimeType     string   `json:"mime_type"`
	SizeBytes    int64    `json:"size_bytes"`
	UploadedFrom string   `json:"uploaded_from"`
	Comment      string   `json:"comment"`
	Latitude     *float64 `json:"latitude"`
	Longitude    *float64 `json:"longitude"`
}

func (h *Handlers) requestObservationMedia(w http.ResponseWriter, r *http.Request) {
	var req requestMediaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MimeType == "" {
		http.Error(w, "mime_type is required", http.StatusBadRequest)
		return
	}

	asset, uploadURL, err := h.service.RequestObservationMediaUpload(r.Context(), auth.UserIDFromContext(r.Context()),
		r.PathValue("obsId"), req.MimeType, req.SizeBytes, req.UploadedFrom, req.Comment, req.Latitude, req.Longitude)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMediaAssetResponse(asset, uploadURL))
}

func (h *Handlers) listObservationMedia(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListObservationMedia(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("obsId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	out := make([]mediaAssetResponse, 0, len(list))
	for _, m := range list {
		out = append(out, toMediaAssetResponse(m, ""))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) confirmObservationMedia(w http.ResponseWriter, r *http.Request) {
	asset, err := h.service.ConfirmObservationMediaUpload(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("mediaId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toMediaAssetResponse(asset, ""))
}

func (h *Handlers) downloadURL(w http.ResponseWriter, r *http.Request) {
	url, err := h.service.DownloadURL(r.Context(), r.PathValue("mediaId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"download_url": url})
}

// --- documents ---

type documentResponse struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	Title        string    `json:"title"`
	Category     string    `json:"category"`
	MediaAssetID string    `json:"media_asset_id"`
	CreatedAt    time.Time `json:"created_at"`
	UploadURL    string    `json:"upload_url,omitempty"`
}

func toDocumentResponse(d observations.Document, uploadURL string) documentResponse {
	return documentResponse{
		ID: d.ID, ProjectID: d.ProjectID, Title: d.Title, Category: d.Category,
		MediaAssetID: d.MediaAssetID, CreatedAt: d.CreatedAt, UploadURL: uploadURL,
	}
}

type createDocumentRequest struct {
	Title     string `json:"title"`
	Category  string `json:"category"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
}

func (h *Handlers) createDocument(w http.ResponseWriter, r *http.Request) {
	var req createDocumentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Title == "" || req.MimeType == "" {
		http.Error(w, "title and mime_type are required", http.StatusBadRequest)
		return
	}
	category := req.Category
	if category == "" {
		category = observations.CategoryGeneral
	}

	doc, uploadURL, err := h.service.CreateDocument(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"),
		req.Title, category, req.MimeType, req.SizeBytes)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toDocumentResponse(doc, uploadURL))
}

func (h *Handlers) listDocuments(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListDocuments(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	out := make([]documentResponse, 0, len(list))
	for _, d := range list {
		out = append(out, toDocumentResponse(d, ""))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getDocument(w http.ResponseWriter, r *http.Request) {
	d, err := h.service.GetDocument(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("docId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toDocumentResponse(d, ""))
}

func (h *Handlers) confirmDocumentUpload(w http.ResponseWriter, r *http.Request) {
	d, err := h.service.ConfirmDocumentUpload(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("docId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toDocumentResponse(d, ""))
}

// --- observation classifications ---

type classificationResponse struct {
	ID             string  `json:"id"`
	OrganizationID *string `json:"organization_id,omitempty"`
	Label          string  `json:"label"`
	SortOrder      int     `json:"sort_order"`
}

func toClassificationResponse(c observations.ObservationClassification) classificationResponse {
	return classificationResponse{ID: c.ID, OrganizationID: c.OrganizationID, Label: c.Label, SortOrder: c.SortOrder}
}

func (h *Handlers) listClassifications(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListClassifications(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("orgId"))
	if err != nil {
		writeObservationError(w, err)
		return
	}
	out := make([]classificationResponse, 0, len(list))
	for _, c := range list {
		out = append(out, toClassificationResponse(c))
	}
	writeJSON(w, http.StatusOK, out)
}

type createClassificationRequest struct {
	OrganizationID *string `json:"organization_id"`
	Label          string  `json:"label"`
	SortOrder      int     `json:"sort_order"`
}

func (h *Handlers) createClassification(w http.ResponseWriter, r *http.Request) {
	var req createClassificationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Label == "" {
		http.Error(w, "label is required", http.StatusBadRequest)
		return
	}
	created, err := h.service.CreateClassification(r.Context(), auth.UserIDFromContext(r.Context()), req.OrganizationID, req.Label, req.SortOrder)
	if err != nil {
		writeObservationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toClassificationResponse(created))
}

func (h *Handlers) deleteClassification(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteClassification(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("classificationId")); err != nil {
		writeObservationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeObservationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, observations.ErrObservationNotFound),
		errors.Is(err, observations.ErrDocumentNotFound),
		errors.Is(err, observations.ErrMediaAssetNotFound),
		errors.Is(err, observations.ErrClassificationNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, observations.ErrNotAMember),
		errors.Is(err, observations.ErrNotAnOrgMember),
		errors.Is(err, observations.ErrPermissionDenied):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, observations.ErrCustomClassificationsNotAvailable):
		http.Error(w, err.Error(), http.StatusPaymentRequired)
	case errors.Is(err, observations.ErrClassificationInUse):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, observations.ErrInvalidOwnerType),
		errors.Is(err, observations.ErrMediaNotPending):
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
