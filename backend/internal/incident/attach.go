package incident

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/storage"
)

// Failure is a stored failure event ready to be grouped.
type Failure struct {
	ProjectID     string
	ServiceID     string
	Environment   string
	EventID       string // stored events.id
	DeploymentID  string // stored deployments.id, may be empty
	ErrorType     string
	Functions     []string
	RouteTemplate string
	OccurredAt    time.Time
	ClockSkew     bool // untrusted timestamp: never reopens an incident (held for review, §33.10)
	Severity      string
}

// Attached reports the grouping result.
type Attached struct {
	IncidentID string
	Created    bool
	Reopened   bool
}

// Attach upserts the incident for f and links the event, inside the caller's transaction so
// event insert, counters and evidence links commit atomically (§8.4). The caller must only call
// Attach for events that were newly inserted (dedupe happens first), so counts never double.
func Attach(ctx context.Context, tx pgx.Tx, f Failure) (Attached, error) {
	fp := Fingerprint(FingerprintInput{
		ProjectID: f.ProjectID, ServiceID: f.ServiceID, Environment: f.Environment,
		ErrorType: f.ErrorType, Functions: f.Functions, RouteTemplate: f.RouteTemplate,
	})
	severity := f.Severity
	if severity == "" {
		severity = "high"
	}
	var dep any
	if f.DeploymentID != "" {
		dep = f.DeploymentID
	}

	var out Attached
	var status, prevStatus string
	err := tx.QueryRow(ctx, `
		WITH prev AS (
		    -- Lock and remember the prior row: PostgreSQL 16 has no OLD in RETURNING.
		    SELECT id, status FROM incidents
		    WHERE project_id = $2 AND service_id = $3 AND environment = $4 AND fingerprint = $5
		    FOR UPDATE
		), up AS (
		INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version,
		                       error_type, route_template, severity, first_seen, last_seen,
		                       first_seen_deployment_id, last_seen_deployment_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''), $9, $10, $10, $11, $11)
		ON CONFLICT (project_id, service_id, environment, fingerprint) DO UPDATE SET
		    occurrence_count = incidents.occurrence_count + 1,
		    -- Out-of-order events: never move first_seen later or last_seen earlier (§32.9).
		    first_seen = LEAST(incidents.first_seen, EXCLUDED.first_seen),
		    last_seen  = GREATEST(incidents.last_seen, EXCLUDED.last_seen),
		    first_seen_deployment_id = CASE WHEN EXCLUDED.first_seen < incidents.first_seen
		        THEN EXCLUDED.first_seen_deployment_id ELSE incidents.first_seen_deployment_id END,
		    last_seen_deployment_id = CASE WHEN EXCLUDED.last_seen >= incidents.last_seen
		        THEN EXCLUDED.last_seen_deployment_id ELSE incidents.last_seen_deployment_id END,
		    -- Reopen only when a trusted occurrence time is after resolution (§33.10).
		    status = CASE WHEN incidents.status = 'RESOLVED' AND NOT $12 AND EXCLUDED.first_seen > incidents.resolved_at
		        THEN 'REOPENED' ELSE incidents.status END,
		    reopen_count = incidents.reopen_count + CASE
		        WHEN incidents.status = 'RESOLVED' AND NOT $12 AND EXCLUDED.first_seen > incidents.resolved_at
		        THEN 1 ELSE 0 END
		RETURNING id, (xmax = 0) AS created, status
		)
		SELECT up.id, up.created, up.status, COALESCE(prev.status, '') FROM up LEFT JOIN prev ON prev.id = up.id`,
		storage.StableID("inc", f.ProjectID, f.ServiceID, f.Environment, fp), f.ProjectID, f.ServiceID, f.Environment, fp, FingerprintVersion,
		NormalizeErrorType(f.ErrorType), f.RouteTemplate, severity, f.OccurredAt, dep, f.ClockSkew,
	).Scan(&out.IncidentID, &out.Created, &status, &prevStatus)
	if err != nil {
		return Attached{}, fmt.Errorf("upsert incident: %w", err)
	}
	out.Reopened = prevStatus == "RESOLVED" && status == "REOPENED"

	if _, err := tx.Exec(ctx, `INSERT INTO incident_events (incident_id, event_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, out.IncidentID, f.EventID); err != nil {
		return Attached{}, fmt.Errorf("link evidence: %w", err)
	}
	return out, nil
}
