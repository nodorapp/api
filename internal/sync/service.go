// Package sync implements ADR-0003's offline-first sync protocol: a
// generic pull (cursor) and push (idempotency-key) endpoint pair, not
// one per module (plan.md's own wording), so a mobile client can
// create a whole offline object graph — a project, then observations,
// documents, checklists, and minutes under it — and push it all in one
// batch once connectivity returns.
package sync

import (
	"context"
	"encoding/json"
	"fmt"
)

type Service struct {
	repo         Repository
	projectScope ProjectScope
	projects     ProjectCreator
	observations ObservationCreator
	documents    DocumentCreator
	checklists   ChecklistCreator
	minutes      MinuteCreator
}

func NewService(repo Repository, projectScope ProjectScope, projects ProjectCreator, observations ObservationCreator, documents DocumentCreator, checklists ChecklistCreator, minutes MinuteCreator) *Service {
	return &Service{
		repo: repo, projectScope: projectScope, projects: projects,
		observations: observations, documents: documents, checklists: checklists, minutes: minutes,
	}
}

// Push applies mutations strictly in the order given: the client is
// responsible for ordering dependencies first (a project's own
// mutation before an observation that references it), and a mutation
// referencing an earlier mutation's ClientUUID in this same batch is
// transparently resolved to the real server id that earlier mutation
// was just given (resolveID). A mutation that fails does not abort the
// batch — ADR-0003 flags conflicts for manual review rather than
// failing the whole sync, so every later mutation is still attempted
// and reported on its own.
func (s *Service) Push(ctx context.Context, userID string, mutations []Mutation) (PushResult, error) {
	manifest, err := json.Marshal(mutations)
	if err != nil {
		return PushResult{}, fmt.Errorf("marshaling manifest: %w", err)
	}
	sessionID, err := s.repo.CreateSyncSession(ctx, userID, manifest)
	if err != nil {
		return PushResult{}, fmt.Errorf("creating sync session: %w", err)
	}

	idMap := map[string]string{}
	results := make([]MutationResult, 0, len(mutations))
	var processedUUIDs, failedUUIDs []string

	for _, m := range mutations {
		result := s.applyMutation(ctx, userID, m, idMap)
		results = append(results, result)
		if result.Status == MutationStatusProcessed {
			processedUUIDs = append(processedUUIDs, m.ClientUUID)
		} else {
			failedUUIDs = append(failedUUIDs, m.ClientUUID)
		}
	}

	status := SessionStatusCompleted
	switch {
	case len(failedUUIDs) > 0 && len(processedUUIDs) > 0:
		status = SessionStatusPartial
	case len(failedUUIDs) > 0 && len(processedUUIDs) == 0:
		status = SessionStatusFailed
	}
	if err := s.repo.CompleteSyncSession(ctx, sessionID, status, processedUUIDs, failedUUIDs); err != nil {
		return PushResult{}, fmt.Errorf("completing sync session: %w", err)
	}

	return PushResult{SyncSessionID: sessionID, Status: status, Results: results}, nil
}

func (s *Service) applyMutation(ctx context.Context, userID string, m Mutation, idMap map[string]string) MutationResult {
	result := MutationResult{ClientUUID: m.ClientUUID, EntityType: m.EntityType}

	if m.IdempotencyKey != "" {
		if serverID, found, err := s.repo.FindMutation(ctx, userID, m.IdempotencyKey); err == nil && found {
			result.Status = MutationStatusProcessed
			result.ServerID = serverID
			if serverID != "" {
				idMap[m.ClientUUID] = serverID
			}
			return result
		}
	}

	serverID, uploadURL, items, err := s.dispatch(ctx, userID, m, idMap)
	if err != nil {
		result.Status = MutationStatusFailed
		result.Error = err.Error()
		return result
	}

	if m.IdempotencyKey != "" {
		_ = s.repo.RecordMutation(ctx, userID, m.IdempotencyKey, m.EntityType, serverID)
	}
	if serverID != "" {
		idMap[m.ClientUUID] = serverID
	}
	result.Status = MutationStatusProcessed
	result.ServerID = serverID
	result.UploadURL = uploadURL
	result.Items = items
	return result
}

func (s *Service) dispatch(ctx context.Context, userID string, m Mutation, idMap map[string]string) (serverID, uploadURL string, items []ChecklistItemResult, err error) {
	switch m.EntityType {
	case EntityTypeProject:
		var p struct {
			OrganizationID   string          `json:"organization_id"`
			Name             string          `json:"name"`
			Address          json.RawMessage `json:"address"`
			Latitude         *float64        `json:"latitude"`
			Longitude        *float64        `json:"longitude"`
			InvestmentAmount *float64        `json:"investment_amount"`
			SurfaceArea      *float64        `json:"surface_area"`
		}
		if err := json.Unmarshal(m.Payload, &p); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		id, err := s.projects.CreateProject(ctx, userID, p.OrganizationID, p.Name, p.Address, p.Latitude, p.Longitude, p.InvestmentAmount, p.SurfaceArea)
		return id, "", nil, err

	case EntityTypeProjectLocationConfirm:
		var lc struct {
			ProjectID string  `json:"project_id"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		}
		if err := json.Unmarshal(m.Payload, &lc); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		projectID := resolveID(idMap, lc.ProjectID)
		err := s.projects.ConfirmProjectLocation(ctx, userID, projectID, lc.Latitude, lc.Longitude)
		return projectID, "", nil, err

	case EntityTypeProjectProgressSnapshot:
		var ps struct {
			ProjectID  string `json:"project_id"`
			RecordedOn string `json:"recorded_on"`
			Percent    int    `json:"percent"`
		}
		if err := json.Unmarshal(m.Payload, &ps); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		id, err := s.projects.LogProjectProgress(ctx, userID, resolveID(idMap, ps.ProjectID), ps.RecordedOn, ps.Percent)
		return id, "", nil, err

	case EntityTypeObservation:
		var o struct {
			ProjectID        string   `json:"project_id"`
			Kind             string   `json:"kind"`
			Comment          string   `json:"comment"`
			ClassificationID *string  `json:"classification_id"`
			Latitude         *float64 `json:"latitude"`
			Longitude        *float64 `json:"longitude"`
		}
		if err := json.Unmarshal(m.Payload, &o); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		// Sync is mobile's own offline-first push channel (ADR-0031) — an
		// observation arriving through it was, by definition, created on
		// mobile, regardless of what the payload itself says.
		id, err := s.observations.CreateObservation(ctx, userID, resolveID(idMap, o.ProjectID), o.Kind, o.Comment, o.ClassificationID, o.Latitude, o.Longitude, "mobile")
		return id, "", nil, err

	case EntityTypeDocument:
		var d struct {
			ProjectID string `json:"project_id"`
			Title     string `json:"title"`
			Category  string `json:"category"`
			MimeType  string `json:"mime_type"`
			SizeBytes int64  `json:"size_bytes"`
		}
		if err := json.Unmarshal(m.Payload, &d); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		id, uploadURL, err := s.documents.CreateDocument(ctx, userID, resolveID(idMap, d.ProjectID), d.Title, d.Category, d.MimeType, d.SizeBytes)
		return id, uploadURL, nil, err

	case EntityTypeChecklist:
		var c struct {
			ProjectID           string `json:"project_id"`
			ChecklistTemplateID string `json:"checklist_template_id"`
			Location            string `json:"location"`
		}
		if err := json.Unmarshal(m.Payload, &c); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		id, items, err := s.checklists.CreateChecklist(ctx, userID, resolveID(idMap, c.ProjectID), c.ChecklistTemplateID, c.Location)
		return id, "", items, err

	case EntityTypeChecklistItemFill:
		var f struct {
			ChecklistID string `json:"checklist_id"`
			ItemID      string `json:"item_id"`
			Passes      *bool  `json:"passes"`
			Comment     string `json:"comment"`
		}
		if err := json.Unmarshal(m.Payload, &f); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		checklistID := resolveID(idMap, f.ChecklistID)
		err := s.checklists.FillChecklistItem(ctx, userID, checklistID, f.ItemID, f.Passes, f.Comment)
		return checklistID, "", nil, err

	case EntityTypeChecklistFinish:
		var fin struct {
			ChecklistID string `json:"checklist_id"`
		}
		if err := json.Unmarshal(m.Payload, &fin); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		checklistID := resolveID(idMap, fin.ChecklistID)
		err := s.checklists.FinishChecklist(ctx, userID, checklistID)
		return checklistID, "", nil, err

	case EntityTypeMinute:
		var mi struct {
			ProjectID    string             `json:"project_id"`
			Topic        string             `json:"topic"`
			Points       []PointInput       `json:"points"`
			Participants []ParticipantInput `json:"participants"`
		}
		if err := json.Unmarshal(m.Payload, &mi); err != nil {
			return "", "", nil, ErrInvalidPayload
		}
		id, err := s.minutes.CreateMinute(ctx, userID, resolveID(idMap, mi.ProjectID), mi.Topic, mi.Points, mi.Participants)
		return id, "", nil, err

	default:
		return "", "", nil, ErrUnknownEntityType
	}
}

// resolveID translates a client-side temp id into the real server id
// it was just assigned earlier in this same batch, if any — otherwise
// id is assumed to already be a real, pre-existing id (e.g. a project
// that existed before this offline session started).
func resolveID(idMap map[string]string, id string) string {
	if real, ok := idMap[id]; ok {
		return real
	}
	return id
}

// Pull returns the next page of changes visible to userID since
// cursor — every project userID is an active member of, and every
// observation/document/checklist/minute under one of those projects,
// oldest first.
func (s *Service) Pull(ctx context.Context, userID string, cursor int64, limit int) (PullPage, error) {
	projectIDs, err := s.projectScope.ListMemberProjectIDs(ctx, userID)
	if err != nil {
		return PullPage{}, fmt.Errorf("listing accessible projects: %w", err)
	}
	if len(projectIDs) == 0 {
		return PullPage{NextCursor: cursor}, nil
	}
	return s.repo.Pull(ctx, projectIDs, cursor, limit)
}
