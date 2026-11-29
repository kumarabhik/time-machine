package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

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

// StreamInvestigationEvents serves progress events (§15.2, roadmap Q04/Q05): JSON when polled
// with ?after=N, otherwise a Server-Sent Events stream resumable with Last-Event-ID.
func (s *Server) StreamInvestigationEvents(ctx context.Context, req gen.StreamInvestigationEventsRequestObject) (gen.StreamInvestigationEventsResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	if req.Params.After != nil {
		rows, err := investigation.Events(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId, int64(*req.Params.After))
		if errors.Is(err, investigation.ErrNotFound) {
			return gen.StreamInvestigationEvents404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
		}
		if err != nil {
			return nil, err
		}
		return gen.StreamInvestigationEvents200JSONResponse{Items: toEvents(rows)}, nil
	}
	if _, err := investigation.Get(ctx, s.Investigations.Pool, p.ProjectID, req.InvestigationId); errors.Is(err, investigation.ErrNotFound) {
		return gen.StreamInvestigationEvents404JSONResponse{NotFoundJSONResponse: notFound(ctx, "investigation")}, nil
	} else if err != nil {
		return nil, err
	}
	var cursor int64
	if req.Params.LastEventID != nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(*req.Params.LastEventID), 10, 64); err == nil && n > 0 {
			cursor = n
		}
	}
	return sseResponse{gen.StreamInvestigationEvents200TexteventStreamResponse{Body: s.sse(ctx, p.ProjectID, req.InvestigationId, cursor)}}, nil
}

// sseResponse adds the headers a proxy in front of the API needs (design §32.9): without
// no-cache and X-Accel-Buffering the stream can be held back until it ends.
type sseResponse struct {
	gen.StreamInvestigationEvents200TexteventStreamResponse
}

func (r sseResponse) VisitStreamInvestigationEventsResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	return r.StreamInvestigationEvents200TexteventStreamResponse.VisitStreamInvestigationEventsResponse(w)
}

// SSE timing; tests shorten them.
const (
	defaultEventPoll = 500 * time.Millisecond
	defaultHeartbeat = 15 * time.Second
	defaultStreamMax = 10 * time.Minute
)

// sse streams events after cursor until the investigation is terminal and drained, the client
// goes away, or StreamMax passes (the client then reconnects with Last-Event-ID).
func (s *Server) sse(ctx context.Context, projectID, id string, cursor int64) io.ReadCloser {
	poll, hb, limit := s.EventPoll, s.Heartbeat, s.StreamMax
	if poll == 0 {
		poll = defaultEventPoll
	}
	if hb == 0 {
		hb = defaultHeartbeat
	}
	if limit == 0 {
		limit = defaultStreamMax
	}
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		write := func(format string, args ...any) bool {
			_, err := fmt.Fprintf(pw, format, args...)
			return err == nil
		}
		if !write("retry: 2000\n\n") {
			return
		}
		lastWrite, deadline := time.Now(), time.Now().Add(limit)
		var endState string // set once the investigation is seen terminal
		for {
			rows, err := investigation.Events(ctx, s.Investigations.Pool, projectID, id, cursor)
			if err != nil {
				if ctx.Err() == nil {
					write("event: error\ndata: %q\n\n", "event stream interrupted; reconnect with Last-Event-ID")
				}
				return
			}
			for _, e := range toEvents(rows) {
				data, err := json.Marshal(e)
				if err != nil {
					return
				}
				if !write("id: %d\nevent: %s\ndata: %s\n\n", e.Sequence, e.EventType, data) {
					return
				}
				cursor, lastWrite = int64(e.Sequence), time.Now()
			}
			if len(rows) == investigation.MaxEventsPerPage {
				continue // more are waiting
			}
			if endState != "" {
				write("event: end\ndata: {\"state\":%q}\n\n", endState)
				return
			}
			if s.AfterEventRead != nil {
				s.AfterEventRead()
			}
			if v, err := investigation.Get(ctx, s.Investigations.Pool, projectID, id); err == nil && investigation.IsTerminal(investigation.State(v.Status)) {
				// The terminal transition may have committed after the read above, with its
				// own event. Read once more before ending so that event is not lost (ERR-035).
				endState = v.Status
				continue
			}
			if time.Now().After(deadline) {
				return
			}
			if time.Since(lastWrite) >= hb {
				if !write(": heartbeat\n\n") {
					return
				}
				lastWrite = time.Now()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(poll):
			}
		}
	}()
	return pr
}
