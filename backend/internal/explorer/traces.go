package explorer

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var (
	ErrNotFound = errors.New("explorer: no such trace in this project")
	ErrInvalid  = errors.New("explorer: invalid request")
)

// MaxTraces bounds a trace listing (contract maximum).
const MaxTraces = 100

var traceRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TraceSummary is one trace in a listing.
type TraceSummary struct {
	TraceID     string    `json:"trace_id"`
	Events      int       `json:"events"`
	Failures    int       `json:"failures"`
	Services    []string  `json:"services"`
	IncidentIDs []string  `json:"incident_ids"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
}

// TraceList is a project's recent traces.
type TraceList struct {
	ProjectID string         `json:"project_id"`
	Items     []TraceSummary `json:"items"`
	Notes     []string       `json:"notes"`
}

// TraceEvent is one stored event of a trace.
type TraceEvent struct {
	EventID       string    `json:"event_id"`
	Service       string    `json:"service"`
	EventType     string    `json:"event_type"`
	Environment   string    `json:"environment"`
	OccurredAt    time.Time `json:"occurred_at"`
	ClockSkew     bool      `json:"clock_skew"`
	RouteTemplate string    `json:"route_template,omitempty"`
	ErrorType     string    `json:"error_type,omitempty"`
	IncidentIDs   []string  `json:"incident_ids"`
}

// Trace is every stored event of one trace in the project.
type Trace struct {
	ProjectID string       `json:"project_id"`
	TraceID   string       `json:"trace_id"`
	Services  []string     `json:"services"`
	Events    []TraceEvent `json:"events"`
	Notes     []string     `json:"notes"`
}

var traceNotes = []string{
	"Events are grouped by the W3C trace ID the SDKs report (the traceparent header); events without one are not shown.",
	"Events are ordered by the time their producers reported; span links are not stored, so the order is not a call tree. A clock-skew flag marks an event whose producer's clock disagreed with ingestion.",
	"Only events this project stored are shown; a trace that also passed through another project's services shows only this project's part.",
}

// Traces lists the project's most recent traces, newest last event first.
func (s *Service) Traces(ctx context.Context, projectID string, limit int) (TraceList, error) {
	if limit < 1 || limit > MaxTraces {
		return TraceList{}, fmt.Errorf("%w: limit %d, want 1 to %d", ErrInvalid, limit, MaxTraces)
	}
	// DISTINCT: an event linked to several incidents is still one event.
	rows, err := s.Pool.Query(ctx, `SELECT e.trace_id, count(DISTINCT e.id),
			count(DISTINCT e.id) FILTER (WHERE e.event_type IN ('http_request_failed', 'business_assertion_failed')),
			array_agg(DISTINCT svc.name ORDER BY svc.name),
			COALESCE(array_agg(DISTINCT ie.incident_id ORDER BY ie.incident_id) FILTER (WHERE ie.incident_id IS NOT NULL), '{}'),
			min(e.occurred_at), max(e.occurred_at)
		FROM events e JOIN services svc ON svc.id = e.service_id
		LEFT JOIN incident_events ie ON ie.event_id = e.id
		WHERE e.project_id = $1 AND e.trace_id IS NOT NULL
		GROUP BY e.trace_id
		ORDER BY max(e.occurred_at) DESC, e.trace_id
		LIMIT $2`, projectID, limit)
	if err != nil {
		return TraceList{}, fmt.Errorf("explorer: traces: %w", err)
	}
	defer rows.Close()
	out := TraceList{ProjectID: projectID, Items: []TraceSummary{}, Notes: append([]string(nil), traceNotes...)}
	for rows.Next() {
		var t TraceSummary
		if err := rows.Scan(&t.TraceID, &t.Events, &t.Failures, &t.Services, &t.IncidentIDs, &t.FirstSeen, &t.LastSeen); err != nil {
			return TraceList{}, err
		}
		out.Items = append(out.Items, t)
	}
	return out, rows.Err()
}

// Trace returns every stored event of traceID in the project, oldest first. A trace with no event
// in this project is ErrNotFound, even if another project stored it.
func (s *Service) Trace(ctx context.Context, projectID, traceID string) (Trace, error) {
	if !traceRe.MatchString(traceID) {
		return Trace{}, fmt.Errorf("%w: a trace ID is 32 lowercase hex characters", ErrInvalid)
	}
	rows, err := s.Pool.Query(ctx, `SELECT e.id, svc.name, e.event_type, e.environment, e.occurred_at, e.clock_skew,
			COALESCE(e.route_template, ''), COALESCE(e.error_type, ''),
			COALESCE(array_agg(ie.incident_id ORDER BY ie.incident_id) FILTER (WHERE ie.incident_id IS NOT NULL), '{}')
		FROM events e JOIN services svc ON svc.id = e.service_id
		LEFT JOIN incident_events ie ON ie.event_id = e.id
		WHERE e.project_id = $1 AND e.trace_id = $2
		GROUP BY e.id, svc.name
		ORDER BY e.occurred_at, e.id`, projectID, traceID)
	if err != nil {
		return Trace{}, fmt.Errorf("explorer: trace: %w", err)
	}
	defer rows.Close()
	out := Trace{ProjectID: projectID, TraceID: traceID, Services: []string{}, Events: []TraceEvent{}, Notes: append([]string(nil), traceNotes...)}
	seen := map[string]bool{}
	for rows.Next() {
		var e TraceEvent
		if err := rows.Scan(&e.EventID, &e.Service, &e.EventType, &e.Environment, &e.OccurredAt, &e.ClockSkew, &e.RouteTemplate, &e.ErrorType, &e.IncidentIDs); err != nil {
			return Trace{}, err
		}
		if !seen[e.Service] {
			seen[e.Service] = true
			out.Services = append(out.Services, e.Service)
		}
		out.Events = append(out.Events, e)
	}
	if err := rows.Err(); err != nil {
		return Trace{}, err
	}
	if len(out.Events) == 0 {
		return Trace{}, ErrNotFound
	}
	return out, nil
}
