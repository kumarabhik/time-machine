package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/investigation"
)

// GetManifest returns the latest Replay Manifest version (design doc §9, roadmap Q04).
func (s *Server) GetManifest(ctx context.Context, req gen.GetManifestRequestObject) (gen.GetManifestResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	m, err := investigation.LatestManifest(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId)
	switch {
	case errors.Is(err, investigation.ErrNotFound):
		return gen.GetManifest404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, investigation.ErrNoManifestYet):
		return gen.GetManifest404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "NO_MANIFEST_YET", "no manifest has been built for this investigation yet"))}, nil
	case err != nil:
		return nil, err
	}
	return gen.GetManifest200JSONResponse{
		ManifestId: m.ID, InvestigationId: req.InvestigationId, ManifestVersion: m.Version, ContentHash: m.Hash,
		Fidelity: gen.Fidelity(m.Fidelity), Content: m.Content, CreatedAt: m.CreatedAt,
	}, nil
}

// GetFeasibility returns per-input status and the resulting fidelity (§33.11, roadmap Q04).
func (s *Server) GetFeasibility(ctx context.Context, req gen.GetFeasibilityRequestObject) (gen.GetFeasibilityResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	r, err := investigation.Feasibility(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId)
	switch {
	case errors.Is(err, investigation.ErrNotFound):
		return gen.GetFeasibility404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	case errors.Is(err, investigation.ErrNoManifestYet):
		return gen.GetFeasibility404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errBody(ctx, "NO_MANIFEST_YET", "feasibility is computed with the first manifest"))}, nil
	case err != nil:
		return nil, err
	}
	out := gen.GetFeasibility200JSONResponse{
		Fidelity: gen.Fidelity(r.Fidelity), CanReplay: r.CanReplay, Message: r.Message,
		RequiresConfirmation: ptr(r.RequiresConfirmation),
	}
	for _, in := range r.Inputs {
		item := struct {
			Name       string          `json:"name"`
			Note       *string         `json:"note,omitempty"`
			OnCodePath *bool           `json:"on_code_path,omitempty"`
			Required   bool            `json:"required"`
			Status     gen.InputStatus `json:"status"`
		}{Name: in.Name, Required: in.Required, Status: gen.InputStatus(in.Status), OnCodePath: ptr(in.OnCodePath), Note: optStr(in.Note)}
		out.Inputs = append(out.Inputs, item)
	}
	return out, nil
}

func toEvents(rows []investigation.EventRow) []gen.InvestigationEvent {
	items := make([]gen.InvestigationEvent, 0, len(rows))
	for _, e := range rows {
		ev := gen.InvestigationEvent{Sequence: int(e.Sequence), EventType: gen.InvestigationEventEventType(e.Type), Payload: e.Payload, CreatedAt: e.CreatedAt}
		if e.Provenance != "" {
			prov := gen.Provenance(e.Provenance)
			ev.Provenance = &prov
		}
		items = append(items, ev)
	}
	return items
}

// StreamInvestigationEvents serves progress events: as JSON for polling (?after=N, roadmap Q04).
func (s *Server) StreamInvestigationEvents(ctx context.Context, req gen.StreamInvestigationEventsRequestObject) (gen.StreamInvestigationEventsResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	var after int64
	if req.Params.After != nil {
		after = int64(*req.Params.After)
	}
	rows, err := investigation.Events(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId, after)
	if errors.Is(err, investigation.ErrNotFound) {
		return gen.StreamInvestigationEvents404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.StreamInvestigationEvents200JSONResponse{Items: toEvents(rows)}, nil
}
