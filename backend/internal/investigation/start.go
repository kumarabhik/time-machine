package investigation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// Errors returned by Start.
var (
	ErrIncidentNotFound    = errors.New("investigation: incident not found")
	ErrOccurrenceNotFound  = errors.New("investigation: occurrence not found for this incident")
	ErrIdempotencyMismatch = errors.New("investigation: idempotency key reused with a different request")
)

// ActiveExistsError means the incident already has an active investigation (§32.9, §33.10).
type ActiveExistsError struct{ ExistingID string }

func (e *ActiveExistsError) Error() string {
	return "investigation: an investigation is already active for this incident: " + e.ExistingID
}

// JobInvestigate is the queue job type that runs an investigation.
const JobInvestigate = "investigate"

// SnapshotMediaType identifies evidence snapshot artifacts.
const SnapshotMediaType = "application/vnd.timemachine.evidence-snapshot+json"

// StartRequest is a validated request to start an investigation.
type StartRequest struct {
	ProjectID        string
	IncidentID       string
	RequestedBy      string
	IdempotencyKey   string
	Mode             string // reproduce_and_repair | reproduce_only
	MaxPatchAttempts int    // 1-3; the server's own budget still applies (§33.15)
	AllowApproximate bool
	OccurrenceID     string // empty: the most recent occurrence
	LLMMode          string // live | replay
	PolicyVersion    string
	// SessionID is the guest demo session that starts this investigation; empty for an admin.
	SessionID string
	// Admit, if set, runs inside the insert's transaction before the insert; an error refuses the
	// start and nothing is written (guest demo limits, DEC-063). An idempotent replay skips it.
	Admit func(ctx context.Context, tx pgx.Tx) error
}

// Started is the queued investigation.
type Started struct {
	InvestigationID string
	IncidentID      string
	Status          State
	SnapshotRef     string
	// Replayed is true when the same idempotency key and body returned an earlier investigation.
	Replayed bool
}

// Snapshot is the evidence pinned at start (§33.10): new events never change a running
// investigation. It is stored as an immutable, pinned artifact.
type Snapshot struct {
	SnapshotVersion int       `json:"snapshot_version"`
	TakenAt         time.Time `json:"taken_at"`
	Incident        struct {
		ID              string    `json:"id"`
		Fingerprint     string    `json:"fingerprint"`
		Environment     string    `json:"environment"`
		ErrorType       string    `json:"error_type"`
		RouteTemplate   string    `json:"route_template"`
		Status          string    `json:"status"`
		OccurrenceCount int64     `json:"occurrence_count"`
		FirstSeen       time.Time `json:"first_seen"`
		LastSeen        time.Time `json:"last_seen"`
	} `json:"incident"`
	Occurrence struct {
		EventID       string    `json:"event_id"`
		PayloadDigest string    `json:"payload_digest"`
		OccurredAt    time.Time `json:"occurred_at"`
		TraceID       string    `json:"trace_id"`
	} `json:"occurrence"`
	Deployment struct {
		ID          string `json:"id"`
		ExternalID  string `json:"external_id"`
		CommitSHA   string `json:"commit_sha"`
		ImageDigest string `json:"image_digest"`
	} `json:"deployment"`
}

// requestHash covers every field that changes what the investigation does.
func requestHash(r StartRequest) (string, error) {
	return storage.CanonicalDigest(map[string]any{
		"mode": r.Mode, "max_patch_attempts": r.MaxPatchAttempts,
		"allow_approximate": r.AllowApproximate, "occurrence_id": r.OccurrenceID,
	})
}

// Start queues an investigation of one incident, pinning one occurrence, its deployment and an
// evidence snapshot (roadmap M05), with at most one active investigation per incident (T04).
func Start(ctx context.Context, pool *pgxpool.Pool, store *artifact.Store, r StartRequest, now func() time.Time) (Started, error) {
	if r.MaxPatchAttempts == 0 {
		r.MaxPatchAttempts = 3
	}
	if r.Mode != "reproduce_and_repair" && r.Mode != "reproduce_only" {
		return Started{}, fmt.Errorf("investigation: invalid mode %q", r.Mode)
	}
	if r.MaxPatchAttempts < 1 || r.MaxPatchAttempts > 3 {
		return Started{}, fmt.Errorf("investigation: max_patch_attempts %d out of range 1-3", r.MaxPatchAttempts)
	}
	hash, err := requestHash(r)
	if err != nil {
		return Started{}, err
	}
	if s, ok, err := byIdempotencyKey(ctx, pool, r, hash); err != nil || ok {
		return s, err
	}

	// The snapshot is read and stored before the transaction (the blob store is not
	// transactional); its content-addressed artifact is pinned inside the transaction.
	snap, err := readSnapshot(ctx, pool, r, now)
	if err != nil {
		return Started{}, err
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return Started{}, err
	}
	art, err := store.Put(ctx, r.ProjectID, SnapshotMediaType, body)
	if err != nil {
		return Started{}, fmt.Errorf("store evidence snapshot: %w", err)
	}

	id := storage.NewID("inv")
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Started{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if r.Admit != nil {
		if err := r.Admit(ctx, tx); err != nil {
			return Started{}, fmt.Errorf("investigation: start refused: %w", err)
		}
	}
	var session any
	if r.SessionID != "" {
		session = r.SessionID
	}
	_, err = tx.Exec(ctx, `INSERT INTO investigations
		(id, incident_id, requested_by, mode, llm_mode, max_patch_attempts, allow_approximate,
		 pinned_occurrence_id, evidence_snapshot_ref, policy_version, idempotency_key, request_hash, session_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		id, r.IncidentID, r.RequestedBy, r.Mode, r.LLMMode, r.MaxPatchAttempts, r.AllowApproximate,
		snap.Occurrence.EventID, art.ID, r.PolicyVersion, r.IdempotencyKey, hash, session)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			_ = tx.Rollback(ctx)
			return conflict(ctx, pool, r, hash, pg.ConstraintName)
		}
		return Started{}, fmt.Errorf("insert investigation: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO artifact_pins (artifact_id, holder_type, holder_id)
		VALUES ($1, 'investigation', $2) ON CONFLICT DO NOTHING`, art.ID, id); err != nil {
		return Started{}, fmt.Errorf("pin evidence snapshot: %w", err)
	}
	if _, err := queue.Enqueue(ctx, tx, queue.NewJob{
		InvestigationID: id, Type: JobInvestigate, IdempotencyKey: "investigate:" + id,
	}); err != nil {
		return Started{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Started{}, fmt.Errorf("commit: %w", err)
	}
	return Started{InvestigationID: id, IncidentID: r.IncidentID, Status: Queued, SnapshotRef: art.ID}, nil
}

// byIdempotencyKey returns the earlier investigation for the same actor and key.
func byIdempotencyKey(ctx context.Context, pool *pgxpool.Pool, r StartRequest, hash string) (Started, bool, error) {
	var s Started
	var prevHash, status string
	err := pool.QueryRow(ctx, `SELECT id, incident_id, status, request_hash, COALESCE(evidence_snapshot_ref, '')
		FROM investigations WHERE requested_by = $1 AND idempotency_key = $2`, r.RequestedBy, r.IdempotencyKey).
		Scan(&s.InvestigationID, &s.IncidentID, &status, &prevHash, &s.SnapshotRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return Started{}, false, nil
	}
	if err != nil {
		return Started{}, false, fmt.Errorf("idempotency lookup: %w", err)
	}
	if prevHash != hash || s.IncidentID != r.IncidentID {
		return Started{}, true, ErrIdempotencyMismatch
	}
	s.Status, s.Replayed = State(status), true
	return s, true, nil
}

// conflict explains a unique violation: a racing request with the same key, or another active
// investigation of the same incident.
func conflict(ctx context.Context, pool *pgxpool.Pool, r StartRequest, hash, constraint string) (Started, error) {
	if s, ok, err := byIdempotencyKey(ctx, pool, r, hash); err != nil || ok {
		return s, err
	}
	var existing string
	err := pool.QueryRow(ctx, `SELECT id FROM investigations WHERE incident_id = $1
		AND status NOT IN ('COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED')`, r.IncidentID).Scan(&existing)
	if err != nil {
		return Started{}, fmt.Errorf("investigation: unique violation on %s, and no active investigation found: %w", constraint, err)
	}
	return Started{}, &ActiveExistsError{ExistingID: existing}
}

// readSnapshot reads the incident, picks the occurrence and its deployment.
func readSnapshot(ctx context.Context, pool *pgxpool.Pool, r StartRequest, now func() time.Time) (Snapshot, error) {
	var s Snapshot
	s.SnapshotVersion, s.TakenAt = 1, now().UTC()
	in := &s.Incident
	err := pool.QueryRow(ctx, `SELECT id, fingerprint, environment, error_type, COALESCE(route_template, ''),
		status, occurrence_count, first_seen, last_seen
		FROM incidents WHERE id = $1 AND project_id = $2`, r.IncidentID, r.ProjectID).
		Scan(&in.ID, &in.Fingerprint, &in.Environment, &in.ErrorType, &in.RouteTemplate,
			&in.Status, &in.OccurrenceCount, &in.FirstSeen, &in.LastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrIncidentNotFound
	}
	if err != nil {
		return s, fmt.Errorf("read incident: %w", err)
	}

	// The occurrence must be a failure event of this incident; the default is the latest one.
	oc, dep := &s.Occurrence, &s.Deployment
	err = pool.QueryRow(ctx, `SELECT e.id, e.payload_digest, e.occurred_at, COALESCE(e.trace_id, ''),
		COALESCE(d.id, ''), COALESCE(d.external_id, ''), COALESCE(d.commit_sha, ''), COALESCE(d.image_digest, '')
		FROM incident_events ie
		JOIN events e ON e.id = ie.event_id
		LEFT JOIN deployments d ON d.id = e.deployment_id
		WHERE ie.incident_id = $1 AND ($2 = '' OR e.id = $2)
		ORDER BY e.occurred_at DESC, e.id DESC
		LIMIT 1`, r.IncidentID, r.OccurrenceID).
		Scan(&oc.EventID, &oc.PayloadDigest, &oc.OccurredAt, &oc.TraceID,
			&dep.ID, &dep.ExternalID, &dep.CommitSHA, &dep.ImageDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrOccurrenceNotFound
	}
	if err != nil {
		return s, fmt.Errorf("read occurrence: %w", err)
	}
	return s, nil
}

// Starter carries Start's dependencies for the API.
type Starter struct {
	Pool          *pgxpool.Pool
	Store         *artifact.Store
	Now           func() time.Time
	PolicyVersion string // e.g. "v3.1"
	LLMMode       string // live | replay
	// Redactor cleans human-supplied context before it is stored (§33.13).
	Redactor interface {
		Redact(payload map[string]any) (map[string]any, []string)
	}
}

// Start fills the server-side fields and starts the investigation.
func (s *Starter) Start(ctx context.Context, r StartRequest) (Started, error) {
	r.PolicyVersion, r.LLMMode = s.PolicyVersion, s.LLMMode
	now := s.Now
	if now == nil {
		now = time.Now
	}
	return Start(ctx, s.Pool, s.Store, r, now)
}
