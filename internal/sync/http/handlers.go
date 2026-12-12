// Package http is the HTTP adapter for the sync module (ADR-0016): it
// translates requests into calls on sync.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/sync"
)

type Handlers struct {
	service *sync.Service
}

func NewHandlers(service *sync.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("GET /sync/pull", requireAuth(http.HandlerFunc(h.pull)))
	mux.Handle("POST /sync/push", requireAuth(http.HandlerFunc(h.push)))
}

// defaultPullLimit and maxPullLimit bound a page's size; no ADR sets
// these, chosen to keep one page's cross-table UNION comfortably sized
// for a mobile client paging through days of offline backlog.
const (
	defaultPullLimit = 200
	maxPullLimit     = 500
)

func (h *Handlers) pull(w http.ResponseWriter, r *http.Request) {
	cursor, _ := strconv.ParseInt(r.URL.Query().Get("cursor"), 10, 64)
	limit := defaultPullLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= maxPullLimit {
			limit = parsed
		}
	}

	page, err := h.service.Pull(r.Context(), auth.UserIDFromContext(r.Context()), cursor, limit)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

type pushRequest struct {
	Mutations []sync.Mutation `json:"mutations"`
}

func (h *Handlers) push(w http.ResponseWriter, r *http.Request) {
	var req pushRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	result, err := h.service.Push(r.Context(), auth.UserIDFromContext(r.Context()), req.Mutations)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeSyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sync.ErrUnknownEntityType), errors.Is(err, sync.ErrInvalidPayload):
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
