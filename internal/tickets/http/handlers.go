// Package http is the HTTP adapter for the tickets module (ADR-0016):
// it translates requests into calls on tickets.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/tickets"
)

type Handlers struct {
	service *tickets.Service
}

func NewHandlers(service *tickets.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("POST /organizations/{id}/tickets", requireAuth(http.HandlerFunc(h.createTicket)))
	mux.Handle("GET /organizations/{id}/tickets", requireAuth(http.HandlerFunc(h.listTickets)))
	mux.Handle("GET /tickets/{ticketId}", requireAuth(http.HandlerFunc(h.getTicket)))
	mux.Handle("POST /tickets/{ticketId}/close", requireAuth(http.HandlerFunc(h.closeTicket)))

	mux.Handle("POST /tickets/{ticketId}/messages", requireAuth(http.HandlerFunc(h.createMessage)))
	mux.Handle("GET /tickets/{ticketId}/messages", requireAuth(http.HandlerFunc(h.listMessages)))

	mux.Handle("POST /ticket-messages/{messageId}/media", requireAuth(http.HandlerFunc(h.requestMessageMedia)))
	mux.Handle("GET /ticket-messages/{messageId}/media", requireAuth(http.HandlerFunc(h.listMessageMedia)))
	mux.Handle("POST /ticket-messages/{messageId}/media/{mediaId}/confirm", requireAuth(http.HandlerFunc(h.confirmMessageMedia)))
	mux.Handle("GET /ticket-media/{mediaId}/download-url", requireAuth(http.HandlerFunc(h.downloadURL)))
}

// --- tickets ---

type ticketResponse struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Title          string    `json:"title"`
	IsClosed       bool      `json:"is_closed"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func toTicketResponse(t tickets.Ticket) ticketResponse {
	return ticketResponse{
		ID:             t.ID,
		OrganizationID: t.OrganizationID,
		Title:          t.Title,
		IsClosed:       t.IsClosed,
		CreatedBy:      t.CreatedBy,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
	}
}

type createTicketRequest struct {
	Title string `json:"title"`
}

func (h *Handlers) createTicket(w http.ResponseWriter, r *http.Request) {
	var req createTicketRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Title == "" {
		http.Error(w, "title is required", http.StatusBadRequest)
		return
	}
	t, err := h.service.CreateTicket(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.Title)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toTicketResponse(t))
}

func (h *Handlers) listTickets(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListTickets(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	out := make([]ticketResponse, 0, len(list))
	for _, t := range list {
		out = append(out, toTicketResponse(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getTicket(w http.ResponseWriter, r *http.Request) {
	t, err := h.service.GetTicket(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("ticketId"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTicketResponse(t))
}

func (h *Handlers) closeTicket(w http.ResponseWriter, r *http.Request) {
	if err := h.service.CloseTicket(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("ticketId")); err != nil {
		writeTicketError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- messages ---

type messageResponse struct {
	ID        string    `json:"id"`
	TicketID  string    `json:"ticket_id"`
	AuthorID  string    `json:"author_id"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

func toMessageResponse(m tickets.Message) messageResponse {
	return messageResponse{ID: m.ID, TicketID: m.TicketID, AuthorID: m.AuthorID, Message: m.Message, CreatedAt: m.CreatedAt}
}

type createMessageRequest struct {
	Message string `json:"message"`
}

func (h *Handlers) createMessage(w http.ResponseWriter, r *http.Request) {
	var req createMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == "" {
		http.Error(w, "message is required", http.StatusBadRequest)
		return
	}
	m, err := h.service.CreateMessage(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("ticketId"), req.Message)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMessageResponse(m))
}

func (h *Handlers) listMessages(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListMessages(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("ticketId"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	out := make([]messageResponse, 0, len(list))
	for _, m := range list {
		out = append(out, toMessageResponse(m))
	}
	writeJSON(w, http.StatusOK, out)
}

// --- message attachments ---

type attachmentResponse struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	MimeType  string `json:"mime_type,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	UploadURL string `json:"upload_url,omitempty"`
}

func toAttachmentResponse(a tickets.Attachment, uploadURL string) attachmentResponse {
	return attachmentResponse{ID: a.ID, Status: a.Status, MimeType: a.MimeType, SizeBytes: a.SizeBytes, UploadURL: uploadURL}
}

type requestMediaRequest struct {
	MimeType     string `json:"mime_type"`
	SizeBytes    int64  `json:"size_bytes"`
	UploadedFrom string `json:"uploaded_from"`
	Comment      string `json:"comment"`
}

func (h *Handlers) requestMessageMedia(w http.ResponseWriter, r *http.Request) {
	var req requestMediaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MimeType == "" {
		http.Error(w, "mime_type is required", http.StatusBadRequest)
		return
	}
	asset, uploadURL, err := h.service.RequestMessageMediaUpload(r.Context(), auth.UserIDFromContext(r.Context()),
		r.PathValue("messageId"), req.MimeType, req.SizeBytes, req.UploadedFrom, req.Comment)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toAttachmentResponse(asset, uploadURL))
}

func (h *Handlers) listMessageMedia(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListMessageMedia(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("messageId"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	out := make([]attachmentResponse, 0, len(list))
	for _, a := range list {
		out = append(out, toAttachmentResponse(a, ""))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) confirmMessageMedia(w http.ResponseWriter, r *http.Request) {
	asset, err := h.service.ConfirmMessageMediaUpload(r.Context(), auth.UserIDFromContext(r.Context()),
		r.PathValue("messageId"), r.PathValue("mediaId"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toAttachmentResponse(asset, ""))
}

func (h *Handlers) downloadURL(w http.ResponseWriter, r *http.Request) {
	url, err := h.service.DownloadURL(r.Context(), r.PathValue("mediaId"))
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"download_url": url})
}

func writeTicketError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tickets.ErrTicketNotFound), errors.Is(err, tickets.ErrMessageNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, tickets.ErrNotAMember), errors.Is(err, tickets.ErrPermissionDenied):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, tickets.ErrTicketClosed):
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
