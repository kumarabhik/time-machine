// Package telemetry ingests SDK/OTel events: validate, redact, deduplicate, store
// (design doc §6, §32.9, roadmap I03/I05).
package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/incident"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

// MaxClockSkew is how far in the future occurred_at may be before it is flagged (§32.9).
const MaxClockSkew = 5 * time.Minute

// Rejection codes returned per event.
const (
	CodeUnknownService       = "UNKNOWN_SERVICE"
	CodeEventPayloadConflict = "EVENT_ID_PAYLOAD_CONFLICT"
)

// Event is one validated ingest event. Payload is the full event as received.
type Event struct {
	SourceEventID      string
	ProducerID         string
	EventType          string
	SchemaVersion      int
	Service            string
	Environment        string
	DeploymentExternal string
	TraceID            string
	RouteTemplate      string
	ErrorType          string
	Functions          []string // in-app stack functions, innermost first (for grouping)
	Severity           string
	OccurredAt         time.Time
	Completeness       map[string]string
	Payload            map[string]any
}

// Rejection explains why one event was not stored.
type Rejection struct {
	EventID string
	Code    string
	Message string
}

// Result summarizes one batch.
type Result struct {
	Accepted   int
	Duplicates int
	Rejected   []Rejection
	ClockSkew  []string
	// StoredIDs maps accepted source event ids to their stored ids.
	StoredIDs map[string]string
	// Incidents maps accepted failure source event ids to the incident they joined.
	Incidents map[string]incident.Attached
}

// failureTypes are the event types that create or update incidents (§7.2).
var failureTypes = map[string]bool{"http_request_failed": true, "business_assertion_failed": true}

// Redactor rewrites an event payload before it is stored. Ingestion is the second redaction pass
// after the SDK (§6.1).
type Redactor interface {
	Redact(payload map[string]any) (redacted map[string]any, alteredFields []string)
}

// Clock is the injected time source.
type Clock interface{ Now() time.Time }

// Service ingests event batches.
type Service struct {
	Pool     *pgxpool.Pool
	Clock    Clock
	Redactor Redactor
}

var errDuplicate = errors.New("duplicate")

// Ingest stores each event in its own transaction so one bad event never blocks the batch.
func (s *Service) Ingest(ctx context.Context, projectID string, events []Event) (Result, error) {
	res := Result{StoredIDs: map[string]string{}, Incidents: map[string]incident.Attached{}}
	now := s.Clock.Now()
	for _, e := range events {
		skew := e.OccurredAt.After(now.Add(MaxClockSkew))
		if skew {
			res.ClockSkew = append(res.ClockSkew, e.SourceEventID)
		}
		id, att, rej, err := s.ingestOne(ctx, projectID, e, skew)
		switch {
		case errors.Is(err, errDuplicate):
			res.Duplicates++
		case err != nil:
			return res, fmt.Errorf("event %s: %w", e.SourceEventID, err)
		case rej != nil:
			res.Rejected = append(res.Rejected, *rej)
		default:
			res.Accepted++
			res.StoredIDs[e.SourceEventID] = id
			if att != nil {
				res.Incidents[e.SourceEventID] = *att
			}
		}
	}
	return res, nil
}

func (s *Service) ingestOne(ctx context.Context, projectID string, e Event, skew bool) (string, *incident.Attached, *Rejection, error) {
	// The digest covers the event exactly as received, so redaction never hides a real conflict.
	digest, err := storage.CanonicalDigest(e.Payload)
	if err != nil {
		return "", nil, nil, err
	}
	payload, altered := e.Payload, []string(nil)
	if s.Redactor != nil {
		payload, altered = s.Redactor.Redact(e.Payload)
	}
	completeness := e.Completeness
	if completeness == nil {
		completeness = map[string]string{}
	}
	if len(altered) > 0 {
		payload = withAltered(payload, altered)
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return "", nil, nil, err
	}
	completenessJSON, err := json.Marshal(completeness)
	if err != nil {
		return "", nil, nil, err
	}

	serviceID := project.ServiceID(e.Service)
	id := storage.StableID("evt", projectID, e.ProducerID, e.SourceEventID)
	var rejection *Rejection
	var attached *incident.Attached
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var known bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM services WHERE id = $1 AND project_id = $2)`,
			serviceID, projectID).Scan(&known); err != nil {
			return err
		}
		if !known {
			rejection = &Rejection{EventID: e.SourceEventID, Code: CodeUnknownService, Message: "service " + e.Service + " is not registered"}
			return nil
		}
		var deploymentID *string
		err = tx.QueryRow(ctx, `INSERT INTO events
			(id, project_id, service_id, deployment_id, deployment_external, producer_id, source_event_id, event_type,
			 schema_version, environment, trace_id, route_template, error_type, occurred_at, clock_skew,
			 payload, payload_digest, capture_completeness)
			VALUES ($1, $2, $3,
			        (SELECT id FROM deployments WHERE service_id = $3 AND external_id = $4),
			        NULLIF($4, ''), $5, $6, $7, $8, $9, NULLIF($10, ''), NULLIF($11, ''), NULLIF($12, ''), $13, $14, $15, $16, $17)
			ON CONFLICT (project_id, producer_id, source_event_id) DO NOTHING
			RETURNING deployment_id`,
			id, projectID, serviceID, e.DeploymentExternal, e.ProducerID, e.SourceEventID, e.EventType,
			e.SchemaVersion, e.Environment, e.TraceID, e.RouteTemplate, e.ErrorType, e.OccurredAt, skew,
			payloadJSON, digest, completenessJSON).Scan(&deploymentID)
		if err == nil {
			if !failureTypes[e.EventType] {
				return nil
			}
			f := incident.Failure{
				ProjectID: projectID, ServiceID: serviceID, Environment: e.Environment, EventID: id,
				ErrorType: e.ErrorType, Functions: e.Functions, RouteTemplate: e.RouteTemplate,
				OccurredAt: e.OccurredAt, ClockSkew: skew, Severity: e.Severity,
			}
			if deploymentID != nil {
				f.DeploymentID = *deploymentID
			}
			a, err := incident.Attach(ctx, tx, f)
			if err != nil {
				return err
			}
			attached = &a
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("insert event: %w", err)
		}
		var existing string
		if err := tx.QueryRow(ctx, `SELECT payload_digest FROM events
			WHERE project_id = $1 AND producer_id = $2 AND source_event_id = $3`,
			projectID, e.ProducerID, e.SourceEventID).Scan(&existing); err != nil {
			return fmt.Errorf("load existing event: %w", err)
		}
		if existing == digest {
			return errDuplicate
		}
		// Same id, different content (scenario S02): quarantine by rejecting, never overwrite.
		rejection = &Rejection{EventID: e.SourceEventID, Code: CodeEventPayloadConflict,
			Message: "event_id already ingested with a different payload"}
		return nil
	})
	return id, attached, rejection, err
}

func withAltered(payload map[string]any, altered []string) map[string]any {
	out := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		out[k] = v
	}
	out["redacted_fields"] = altered
	return out
}
