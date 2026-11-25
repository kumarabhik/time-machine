// Package timeline builds the unified history view and the incident docket (design doc §7.1,
// §15, §28.6, roadmap T03). A failure after a deployment is a lead, not proof of causation.
package timeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kinds of timeline items.
const (
	KindCommit         = "commit"
	KindDeployment     = "deployment"
	KindFailure        = "failure"
	KindIncidentOpened = "incident_opened"
)

// Item is one entry. Commit titles are untrusted text (first line only, truncated).
type Item struct {
	ID           string
	Kind         string
	OccurredAt   time.Time
	Title        string
	CommitSHA    string
	DeploymentID string // external deployment id
	IncidentID   string
}

// Query filters the timeline.
type Query struct {
	ProjectID string
	From, To  *time.Time
	Cursor    string
	Limit     int
}

// ErrBadCursor means the cursor was not produced by this API.
var ErrBadCursor = errors.New("timeline: invalid cursor")

type cursor struct {
	T  time.Time `json:"t"`
	ID string    `json:"id"`
}

func encodeCursor(it Item) string {
	b, _ := json.Marshal(cursor{T: it.OccurredAt, ID: it.ID})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, ErrBadCursor
	}
	var c cursor
	if err := json.Unmarshal(b, &c); err != nil || c.ID == "" {
		return cursor{}, ErrBadCursor
	}
	return c, nil
}

// Service reads the timeline and docket.
type Service struct{ Pool *pgxpool.Pool }

// Timeline returns items newest first with keyset pagination on (occurred_at, id).
func (s *Service) Timeline(ctx context.Context, q Query) ([]Item, string, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	var curT *time.Time
	var curID string
	if q.Cursor != "" {
		c, err := decodeCursor(q.Cursor)
		if err != nil {
			return nil, "", err
		}
		curT, curID = &c.T, c.ID
	}
	rows, err := s.Pool.Query(ctx, `
		WITH items AS (
		    SELECT c.id, 'commit' AS kind, c.committed_at AS occurred_at,
		           left(split_part(c.message, E'\n', 1), 120) AS title,
		           c.sha AS commit_sha, NULL::text AS deployment_id, NULL::text AS incident_id
		    FROM commits c JOIN repositories r ON r.id = c.repository_id
		    WHERE r.project_id = $1
		  UNION ALL
		    SELECT d.id, 'deployment', d.deployed_at,
		           'Deploy ' || d.external_id || ' (' || left(d.commit_sha, 7) || ') to ' || d.environment,
		           d.commit_sha, d.external_id, NULL
		    FROM deployments d WHERE d.project_id = $1
		  UNION ALL
		    SELECT e.id, 'failure', e.occurred_at,
		           COALESCE(e.error_type, e.event_type) || COALESCE(' on ' || e.route_template, ''),
		           dep.commit_sha, e.deployment_external, ie.incident_id
		    FROM events e
		    LEFT JOIN deployments dep ON dep.id = e.deployment_id
		    LEFT JOIN incident_events ie ON ie.event_id = e.id
		    WHERE e.project_id = $1 AND e.event_type IN ('http_request_failed', 'business_assertion_failed')
		  UNION ALL
		    SELECT i.id || ':opened', 'incident_opened', i.first_seen,
		           'Incident opened: ' || i.error_type || COALESCE(' on ' || i.route_template, ''),
		           NULL, NULL, i.id
		    FROM incidents i WHERE i.project_id = $1
		)
		SELECT id, kind, occurred_at, title, COALESCE(commit_sha, ''), COALESCE(deployment_id, ''), COALESCE(incident_id, '')
		FROM items
		WHERE ($2::timestamptz IS NULL OR occurred_at >= $2)
		  AND ($3::timestamptz IS NULL OR occurred_at <= $3)
		  AND ($4::timestamptz IS NULL OR (occurred_at, id) < ($4, $5))
		ORDER BY occurred_at DESC, id DESC
		LIMIT $6`, q.ProjectID, q.From, q.To, curT, curID, q.Limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("timeline: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		var it Item
		err := r.Scan(&it.ID, &it.Kind, &it.OccurredAt, &it.Title, &it.CommitSHA, &it.DeploymentID, &it.IncidentID)
		it.Title = strings.ToValidUTF8(it.Title, "?")
		return it, err
	})
	if err != nil {
		return nil, "", fmt.Errorf("timeline rows: %w", err)
	}
	next := ""
	if len(items) > q.Limit {
		items = items[:q.Limit]
		next = encodeCursor(items[len(items)-1])
	}
	return items, next, nil
}

// Incident is a docket entry.
type Incident struct {
	ID, Service, Environment, Fingerprint, ErrorType, RouteTemplate, Severity, Status string
	FingerprintVersion                                                                int
	FirstSeen, LastSeen                                                               time.Time
	OccurrenceCount                                                                   int64
	ReopenCount                                                                       int
	FirstSeenDeploymentID, LastSeenDeploymentID, CommitSHA, ActiveInvestigationID     string
}

// ErrNotFound means the incident does not exist in this project.
var ErrNotFound = errors.New("timeline: not found")

const incidentSelect = `
	SELECT i.id, s.name, i.environment, i.fingerprint, i.error_type, COALESCE(i.route_template, ''), i.severity,
	       i.status, i.fingerprint_version, i.first_seen, i.last_seen, i.occurrence_count, i.reopen_count,
	       COALESCE(fd.external_id, ''), COALESCE(ld.external_id, ''), COALESCE(ld.commit_sha, ''),
	       COALESCE((SELECT inv.id FROM investigations inv WHERE inv.incident_id = i.id
	                 AND inv.status NOT IN ('COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED')), '')
	FROM incidents i
	JOIN services s ON s.id = i.service_id
	LEFT JOIN deployments fd ON fd.id = i.first_seen_deployment_id
	LEFT JOIN deployments ld ON ld.id = i.last_seen_deployment_id`

func scanIncident(r pgx.Row) (Incident, error) {
	var i Incident
	err := r.Scan(&i.ID, &i.Service, &i.Environment, &i.Fingerprint, &i.ErrorType, &i.RouteTemplate, &i.Severity,
		&i.Status, &i.FingerprintVersion, &i.FirstSeen, &i.LastSeen, &i.OccurrenceCount, &i.ReopenCount,
		&i.FirstSeenDeploymentID, &i.LastSeenDeploymentID, &i.CommitSHA, &i.ActiveInvestigationID)
	return i, err
}

// Incidents lists the docket, most recently seen first. status filters when non-empty.
func (s *Service) Incidents(ctx context.Context, projectID, status string) ([]Incident, error) {
	rows, err := s.Pool.Query(ctx, incidentSelect+`
		WHERE i.project_id = $1 AND ($2 = '' OR i.status = $2)
		ORDER BY i.last_seen DESC, i.id`, projectID, status)
	if err != nil {
		return nil, fmt.Errorf("incidents: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Incident, error) { return scanIncident(r) })
}

// Incident returns one incident.
func (s *Service) Incident(ctx context.Context, projectID, id string) (Incident, error) {
	inc, err := scanIncident(s.Pool.QueryRow(ctx, incidentSelect+` WHERE i.project_id = $1 AND i.id = $2`, projectID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Incident{}, ErrNotFound
	}
	return inc, err
}

// Evidence is one event linked to an incident. Payload is the redacted stored event.
type Evidence struct {
	ID            string
	EventType     string
	OccurredAt    time.Time
	IngestedAt    time.Time
	DeploymentID  string
	TraceID       string
	PayloadDigest string
	Payload       map[string]any
}

// IncidentEvidence lists an incident's events, newest first (bounded).
func (s *Service) IncidentEvidence(ctx context.Context, projectID, incidentID string) ([]Evidence, error) {
	if _, err := s.Incident(ctx, projectID, incidentID); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT e.id, e.event_type, e.occurred_at, e.ingested_at, COALESCE(e.deployment_external, ''),
		       COALESCE(e.trace_id, ''), e.payload_digest, e.payload
		FROM incident_events ie JOIN events e ON e.id = ie.event_id
		WHERE ie.incident_id = $1 AND e.project_id = $2
		ORDER BY e.occurred_at DESC, e.id DESC
		LIMIT 200`, incidentID, projectID)
	if err != nil {
		return nil, fmt.Errorf("evidence: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Evidence, error) {
		var ev Evidence
		err := r.Scan(&ev.ID, &ev.EventType, &ev.OccurredAt, &ev.IngestedAt, &ev.DeploymentID, &ev.TraceID,
			&ev.PayloadDigest, &ev.Payload)
		return ev, err
	})
}
