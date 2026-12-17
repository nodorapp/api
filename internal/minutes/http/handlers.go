// Package http is the HTTP adapter for the minutes module (ADR-0016): it
// translates requests into calls on minutes.Service and contains no
// business logic of its own.
package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nodorapp/api/internal/minutes"
	"github.com/nodorapp/api/internal/platform/auth"
)

type Handlers struct {
	service *minutes.Service
}

func NewHandlers(service *minutes.Service) *Handlers {
	return &Handlers{service: service}
}

func (h *Handlers) Register(mux *http.ServeMux, requireAuth func(http.Handler) http.Handler) {
	mux.Handle("POST /projects/{id}/minutes", requireAuth(http.HandlerFunc(h.createMinute)))
	mux.Handle("GET /projects/{id}/minutes", requireAuth(http.HandlerFunc(h.listMinutes)))
	mux.Handle("GET /minutes/{minuteId}", requireAuth(http.HandlerFunc(h.getMinute)))
	mux.Handle("POST /minutes/{minuteId}/finish", requireAuth(http.HandlerFunc(h.finishMinute)))
	mux.Handle("POST /minutes/{minuteId}/sign", requireAuth(http.HandlerFunc(h.signMinute)))
	mux.Handle("POST /minutes/{minuteId}/versions", requireAuth(http.HandlerFunc(h.createMinuteVersion)))
}

type pointResponse struct {
	Point      string `json:"point"`
	Conclusion string `json:"conclusion,omitempty"`
}

type participantResponse struct {
	UserID         string `json:"user_id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	OrganizationID string `json:"organization_id"`
	Signed         bool   `json:"signed"`
}

type minuteResponse struct {
	ID           string                `json:"id"`
	ProjectID    string                `json:"project_id"`
	Version      int                   `json:"version"`
	IsCurrent    bool                  `json:"is_current"`
	Topic        string                `json:"topic"`
	IsFinished   bool                  `json:"is_finished"`
	Points       []pointResponse       `json:"points,omitempty"`
	Participants []participantResponse `json:"participants,omitempty"`
	// ParticipantCount is always right, whether or not Participants was
	// filled in — see ChecklistTemplate.ItemCount's comment for why the
	// list endpoint needs this instead of len(Participants).
	ParticipantCount int `json:"participant_count"`
}

func toMinuteResponse(m minutes.Minute, points []minutes.MinutePoint, participants []minutes.MinuteParticipant) minuteResponse {
	resp := minuteResponse{
		ID: m.ID, ProjectID: m.ProjectID, Version: m.Version, IsCurrent: m.IsCurrent,
		Topic: m.Topic, IsFinished: m.IsFinished, ParticipantCount: m.ParticipantCount,
	}
	for _, p := range points {
		resp.Points = append(resp.Points, pointResponse{Point: p.Point, Conclusion: p.Conclusion})
	}
	for _, p := range participants {
		resp.Participants = append(resp.Participants, participantResponse{
			UserID: p.UserID, Email: p.UserEmail, Name: p.UserName, OrganizationID: p.OrganizationID, Signed: p.Signed,
		})
	}
	if participants != nil {
		resp.ParticipantCount = len(participants)
	}
	return resp
}

type pointRequest struct {
	Point      string `json:"point"`
	Conclusion string `json:"conclusion"`
}

type participantRequest struct {
	UserID         string `json:"user_id"`
	OrganizationID string `json:"organization_id"`
}

type createMinuteRequest struct {
	Topic        string               `json:"topic"`
	Points       []pointRequest       `json:"points"`
	Participants []participantRequest `json:"participants"`
}

func (h *Handlers) createMinute(w http.ResponseWriter, r *http.Request) {
	var req createMinuteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Topic == "" {
		http.Error(w, "topic is required", http.StatusBadRequest)
		return
	}

	points := make([]minutes.PointInput, 0, len(req.Points))
	for _, p := range req.Points {
		points = append(points, minutes.PointInput{Point: p.Point, Conclusion: p.Conclusion})
	}
	participants := make([]minutes.Participant, 0, len(req.Participants))
	for _, p := range req.Participants {
		participants = append(participants, minutes.Participant{UserID: p.UserID, OrganizationID: p.OrganizationID})
	}

	m, mPoints, mParticipants, err := h.service.CreateMinute(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"), req.Topic, points, participants)
	if err != nil {
		writeMinutesError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMinuteResponse(m, mPoints, mParticipants))
}

func (h *Handlers) listMinutes(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.ListMinutes(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeMinutesError(w, err)
		return
	}
	out := make([]minuteResponse, 0, len(list))
	for _, m := range list {
		out = append(out, toMinuteResponse(m, nil, nil))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) getMinute(w http.ResponseWriter, r *http.Request) {
	m, points, participants, err := h.service.GetMinute(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("minuteId"))
	if err != nil {
		writeMinutesError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toMinuteResponse(m, points, participants))
}

func (h *Handlers) finishMinute(w http.ResponseWriter, r *http.Request) {
	if err := h.service.FinishMinute(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("minuteId")); err != nil {
		writeMinutesError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) signMinute(w http.ResponseWriter, r *http.Request) {
	if err := h.service.SignMinute(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("minuteId")); err != nil {
		writeMinutesError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createMinuteVersionRequest struct {
	Topic  string         `json:"topic"`
	Points []pointRequest `json:"points"`
}

func (h *Handlers) createMinuteVersion(w http.ResponseWriter, r *http.Request) {
	var req createMinuteVersionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Topic == "" {
		http.Error(w, "topic is required", http.StatusBadRequest)
		return
	}
	points := make([]minutes.PointInput, 0, len(req.Points))
	for _, p := range req.Points {
		points = append(points, minutes.PointInput{Point: p.Point, Conclusion: p.Conclusion})
	}

	m, mPoints, mParticipants, err := h.service.CreateMinuteVersion(r.Context(), auth.UserIDFromContext(r.Context()), r.PathValue("minuteId"), req.Topic, points)
	if err != nil {
		writeMinutesError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toMinuteResponse(m, mPoints, mParticipants))
}

func writeMinutesError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, minutes.ErrMinuteNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, minutes.ErrNotAMember),
		errors.Is(err, minutes.ErrPermissionDenied),
		errors.Is(err, minutes.ErrNotAParticipant):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, minutes.ErrMinuteNotCurrent),
		errors.Is(err, minutes.ErrMinuteFinished):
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
