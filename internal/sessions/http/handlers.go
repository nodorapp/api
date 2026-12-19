// Package http is the HTTP adapter for the sessions module (ADR-0016): it
// translates requests into calls on sessions.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/nodorapp/api/internal/platform/auth"
	"github.com/nodorapp/api/internal/sessions"
)

type Handlers struct {
	service *sessions.Service
}

func NewHandlers(service *sessions.Service) *Handlers {
	return &Handlers{service: service}
}

// Register wires this module's routes onto the shared mux. requireAuth
// guards every route except login and refresh, which are how a client gets
// an access token in the first place (ADR-0029).
func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.HandleFunc("POST /auth/login", h.login)
	mux.HandleFunc("POST /auth/refresh", h.refresh)
	mux.Handle("GET /auth/sessions", requireAuth(http.HandlerFunc(h.listSessions)))
	mux.Handle("DELETE /auth/sessions/{id}", requireAuth(http.HandlerFunc(h.revokeSession)))
	mux.Handle("PUT /auth/push-tokens", requireAuth(http.HandlerFunc(h.upsertPushToken)))
}

type loginRequest struct {
	IDToken    string `json:"id_token"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	// AccountReactivated: see LoginResult's own doc comment — always
	// false from Refresh, since reactivation only happens at Login's
	// Firebase-token-exchange step.
	AccountReactivated bool `json:"account_reactivated"`
}

func (h *Handlers) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.IDToken == "" || req.DeviceID == "" {
		http.Error(w, "id_token and device_id are required", http.StatusBadRequest)
		return
	}

	result, err := h.service.Login(r.Context(), req.IDToken, req.DeviceID, req.DeviceName, req.Platform, clientIP(r))
	if err != nil {
		if errors.Is(err, sessions.ErrInvalidFirebaseToken) {
			http.Error(w, "invalid firebase id token", http.StatusUnauthorized)
			return
		}
		http.Error(w, "login failed", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken:        result.AccessToken,
		RefreshToken:       result.RefreshToken,
		AccountReactivated: result.AccountReactivated,
	})
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func (h *Handlers) refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RefreshToken == "" {
		http.Error(w, "refresh_token is required", http.StatusBadRequest)
		return
	}

	result, err := h.service.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, sessions.ErrInvalidRefreshToken) {
			http.Error(w, "invalid or revoked refresh token", http.StatusUnauthorized)
			return
		}
		http.Error(w, "refresh failed", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, tokenResponse{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken})
}

type sessionResponse struct {
	ID         string `json:"id"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
	LastUsedAt string `json:"last_used_at"`
	CreatedAt  string `json:"created_at"`
}

func (h *Handlers) listSessions(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())

	list, err := h.service.ListSessions(r.Context(), userID)
	if err != nil {
		http.Error(w, "listing sessions failed", http.StatusInternalServerError)
		return
	}

	out := make([]sessionResponse, 0, len(list))
	for _, s := range list {
		out = append(out, sessionResponse{
			ID:         s.ID,
			DeviceID:   s.DeviceID,
			DeviceName: s.DeviceName,
			Platform:   s.Platform,
			LastUsedAt: s.LastUsedAt.Format(time.RFC3339),
			CreatedAt:  s.CreatedAt.Format(time.RFC3339),
		})
	}

	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) revokeSession(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	sessionID := r.PathValue("id")

	err := h.service.RevokeSession(r.Context(), userID, sessionID)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, sessions.ErrSessionNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
	case errors.Is(err, sessions.ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	default:
		http.Error(w, "revoking session failed", http.StatusInternalServerError)
	}
}

type pushTokenRequest struct {
	DeviceID string `json:"device_id"`
	FCMToken string `json:"fcm_token"`
}

func (h *Handlers) upsertPushToken(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())

	var req pushTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeviceID == "" || req.FCMToken == "" {
		http.Error(w, "device_id and fcm_token are required", http.StatusBadRequest)
		return
	}

	if err := h.service.UpsertDevicePushToken(r.Context(), userID, req.DeviceID, req.FCMToken); err != nil {
		http.Error(w, "upserting push token failed", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
