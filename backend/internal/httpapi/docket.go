package httpapi

import (
	"context"
	"encoding/json"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/timeline"
)

func ptr[T any](v T) *T { return &v }

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func notFound(ctx context.Context, what string) gen.NotFoundJSONResponse {
	return gen.NotFoundJSONResponse(errBody(ctx, "NOT_FOUND", what+" not found"))
}

// sameProject hides other projects' resources behind 404 (tenant scoping, §18).
func sameProject(ctx context.Context, projectID string) bool {
	p, ok := auth.FromContext(ctx)
	return ok && p.ProjectID == projectID
}

// GetTimeline returns commits, deployments, failures and incident openings, newest first (T03).
func (s *Server) GetTimeline(ctx context.Context, req gen.GetTimelineRequestObject) (gen.GetTimelineResponseObject, error) {
	if !sameProject(ctx, req.ProjectId) {
		return gen.GetTimeline404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	q := timeline.Query{ProjectID: req.ProjectId, From: req.Params.From, To: req.Params.To}
	if req.Params.Cursor != nil {
		q.Cursor = *req.Params.Cursor
	}
	if req.Params.Limit != nil {
		q.Limit = *req.Params.Limit
	}
	items, next, err := s.Timeline.Timeline(ctx, q)
	if errors.Is(err, timeline.ErrBadCursor) {
		return gen.GetTimeline404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "INVALID_CURSOR", err.Error()))}, nil
	}
	if err != nil {
		return nil, err
	}
	page := gen.GetTimeline200JSONResponse{Items: make([]gen.TimelineItem, 0, len(items)), NextCursor: optStr(next)}
	for _, it := range items {
		page.Items = append(page.Items, gen.TimelineItem{
			Id: it.ID, Kind: gen.TimelineItemKind(it.Kind), OccurredAt: it.OccurredAt.UTC(), Title: it.Title,
			CommitSha: optStr(it.CommitSHA), DeploymentId: optStr(it.DeploymentID), IncidentId: optStr(it.IncidentID),
		})
	}
	return page, nil
}

func toIncident(i timeline.Incident) gen.Incident {
	return gen.Incident{
		Id: i.ID, Service: i.Service, Environment: i.Environment, Fingerprint: i.Fingerprint,
		FingerprintVersion: ptr(i.FingerprintVersion), ErrorType: i.ErrorType, RouteTemplate: optStr(i.RouteTemplate),
		Severity: gen.IncidentSeverity(i.Severity), Status: gen.IncidentStatus(i.Status),
		FirstSeen: i.FirstSeen.UTC(), LastSeen: i.LastSeen.UTC(), OccurrenceCount: int(i.OccurrenceCount),
		ReopenCount: ptr(i.ReopenCount), FirstSeenDeploymentId: optStr(i.FirstSeenDeploymentID),
		LastSeenDeploymentId: optStr(i.LastSeenDeploymentID), CommitSha: optStr(i.CommitSHA),
		ActiveInvestigationId: optStr(i.ActiveInvestigationID),
	}
}

// ListIncidents is the docket (U02).
func (s *Server) ListIncidents(ctx context.Context, req gen.ListIncidentsRequestObject) (gen.ListIncidentsResponseObject, error) {
	if !sameProject(ctx, req.ProjectId) {
		return gen.ListIncidents200JSONResponse{Items: []gen.Incident{}}, nil
	}
	status := ""
	if req.Params.Status != nil {
		status = string(*req.Params.Status)
	}
	incs, err := s.Timeline.Incidents(ctx, req.ProjectId, status)
	if err != nil {
		return nil, err
	}
	out := gen.ListIncidents200JSONResponse{Items: make([]gen.Incident, 0, len(incs))}
	for _, i := range incs {
		out.Items = append(out.Items, toIncident(i))
	}
	return out, nil
}

// GetIncident returns one docket entry.
func (s *Server) GetIncident(ctx context.Context, req gen.GetIncidentRequestObject) (gen.GetIncidentResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	inc, err := s.Timeline.Incident(ctx, p.ProjectID, req.IncidentId)
	if errors.Is(err, timeline.ErrNotFound) {
		return gen.GetIncident404JSONResponse{NotFoundJSONResponse: notFound(ctx, "incident")}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.GetIncident200JSONResponse(toIncident(inc)), nil
}

// GetIncidentEvents returns the incident's evidence (redacted payloads only).
func (s *Server) GetIncidentEvents(ctx context.Context, req gen.GetIncidentEventsRequestObject) (gen.GetIncidentEventsResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	evs, err := s.Timeline.IncidentEvidence(ctx, p.ProjectID, req.IncidentId)
	if errors.Is(err, timeline.ErrNotFound) {
		return gen.GetIncidentEvents404JSONResponse{NotFoundJSONResponse: notFound(ctx, "incident")}, nil
	}
	if err != nil {
		return nil, err
	}
	out := gen.GetIncidentEvents200JSONResponse{Items: make([]gen.EvidenceEvent, 0, len(evs))}
	for _, ev := range evs {
		item := gen.EvidenceEvent{
			EvidenceId: ev.ID, EventType: ev.EventType, OccurredAt: ev.OccurredAt.UTC(), IngestedAt: ptr(ev.IngestedAt.UTC()),
			DeploymentId: optStr(ev.DeploymentID), TraceId: optStr(ev.TraceID), PayloadDigest: optStr(ev.PayloadDigest),
		}
		// Request and error come straight from the stored (already redacted) payload.
		if raw, ok := ev.Payload["request"]; ok {
			var r gen.CapturedRequest
			if remarshal(raw, &r) == nil {
				item.Request = &r
			}
		}
		if raw, ok := ev.Payload["error"]; ok {
			var e gen.CapturedError
			if remarshal(raw, &e) == nil {
				item.Error = &e
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func remarshal(in any, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
