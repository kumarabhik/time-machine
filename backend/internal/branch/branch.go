// Package branch holds branching timelines (design doc A24.2, roadmap P2-01, DEC-068).
//
// A branch replays the investigation's pinned scenario with exactly one factor changed from the
// manifest: another commit of the same repository, or one change to the captured request. The
// result is the branch's run compared to the incident's strict signature, decided from trusted
// observations only. The AI never judges a branch (AGENTS.md Rule 5).
package branch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/experiment"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/storage"
)

// JobType is the worker job that replays one branch.
const JobType = queue.JobBranch

// MaxPerInvestigation bounds the replays one investigation can ask for.
const MaxPerInvestigation = 5

// Limits that the contract states for a request override.
const (
	maxLabel         = 80
	maxPath          = 2048
	maxHeaders       = 20
	maxHeaderValue   = 1024
	maxOverrideBytes = 64 << 10
)

// Kind is the one factor a branch changes.
type Kind string

// Kinds (contract CreateBranchRequest.kind).
const (
	KindCommit          Kind = "COMMIT"
	KindRequestOverride Kind = "REQUEST_OVERRIDE"
)

// Status is where a branch is in its life (contract Branch.status).
type Status string

// Statuses. INCOMPATIBLE means the branch could not be compared fairly (for example the commit's
// migrations differ), so it was not run.
const (
	Queued       Status = "QUEUED"
	Running      Status = "RUNNING"
	Completed    Status = "COMPLETED"
	Incompatible Status = "INCOMPATIBLE"
	Failed       Status = "FAILED"
)

// Comparison is a branch's run against the incident's strict failure signature.
type Comparison string

// Comparisons (contract BranchResult.comparison). Anything the evidence cannot decide is NotRun.
const (
	SameFailure      Comparison = "SAME_FAILURE"
	FailureGone      Comparison = "FAILURE_GONE"
	DifferentFailure Comparison = "DIFFERENT_FAILURE"
	NotRun           Comparison = "NOT_RUN"
)

// Errors.
var (
	ErrNotFound = errors.New("branch: investigation not found")
	// ErrNotReady means the investigation has no manifest, or has not reproduced the baseline yet,
	// or ended without one: there is nothing to branch from.
	ErrNotReady = errors.New("branch: the investigation is not ready for branches")
	ErrLimit    = errors.New("branch: the investigation has reached its limit of branches")
	ErrInvalid  = errors.New("branch: invalid request")
)

// Request is what a caller asks for.
type Request struct {
	Kind            Kind
	Label           string
	CommitSHA       string
	RequestOverride json.RawMessage
}

// Prepared is a validated request: the delta, its canonical hash and the assumptions it makes.
type Prepared struct {
	Kind        Kind
	Label       string
	Delta       json.RawMessage
	Hash        string
	Assumptions []string
}

// Result is the stored outcome of a branch's run.
type Result struct {
	Comparison    Comparison `json:"comparison"`
	Reason        string     `json:"reason"`
	OutcomeClass  string     `json:"outcome_class,omitempty"`
	HTTPStatus    int        `json:"http_status,omitempty"`
	RunID         string     `json:"run_id,omitempty"`
	SignatureHash string     `json:"signature_hash,omitempty"`
	CommitSHA     string     `json:"commit_sha,omitempty"`
}

// Branch is one stored branching timeline.
type Branch struct {
	ID, InvestigationID string
	Parent              string
	Kind                Kind
	Label               string
	Delta               json.RawMessage
	DeltaHash           string
	Assumptions         []string
	Status              Status
	Result              *Result
	Fidelity            string
	CreatedAt           time.Time
	CompletedAt         *time.Time
}

var sha40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Prepare validates a request against the manifest's failing commit and builds its delta.
func Prepare(req Request, failingCommit string) (Prepared, error) {
	label := strings.TrimSpace(req.Label)
	if n := utf8.RuneCountInString(label); n < 1 || n > maxLabel {
		return Prepared{}, fmt.Errorf("%w: label must be 1 to %d characters", ErrInvalid, maxLabel)
	}
	p := Prepared{Kind: req.Kind, Label: label}
	var delta map[string]any
	switch req.Kind {
	case KindCommit:
		if len(req.RequestOverride) > 0 {
			return p, fmt.Errorf("%w: a commit branch changes the commit only", ErrInvalid)
		}
		if !sha40.MatchString(req.CommitSHA) {
			return p, fmt.Errorf("%w: commit_sha must be 40 lowercase hex characters", ErrInvalid)
		}
		if req.CommitSHA == failingCommit {
			return p, fmt.Errorf("%w: that is the failing commit; a branch changes one factor", ErrInvalid)
		}
		delta = map[string]any{"commit_sha": req.CommitSHA}
		p.Assumptions = []string{
			"the same scenario, fixture, random seed, frozen clock and recorded dependencies as the baseline",
			"the commit's migrations are identical to the failing commit's (otherwise the branch is not run)",
		}
	case KindRequestOverride:
		if req.CommitSHA != "" {
			return p, fmt.Errorf("%w: a request branch changes the request only", ErrInvalid)
		}
		if len(req.RequestOverride) == 0 {
			return p, fmt.Errorf("%w: request_override is required", ErrInvalid)
		}
		o, err := checkOverride(req.RequestOverride)
		if err != nil {
			return p, err
		}
		delta = map[string]any{"request_override": o}
		p.Assumptions = []string{
			"the failing commit, fixture, random seed, frozen clock and recorded dependencies are unchanged",
			"only the named parts of the failing request differ from the captured request",
		}
	default:
		return p, fmt.Errorf("%w: kind must be COMMIT or REQUEST_OVERRIDE", ErrInvalid)
	}
	b, err := json.Marshal(delta)
	if err != nil {
		return p, fmt.Errorf("branch delta: %w", err)
	}
	p.Delta = b
	if p.Hash, err = storage.CanonicalDigest(map[string]any{"kind": string(req.Kind), "delta": delta}); err != nil {
		return p, err
	}
	return p, nil
}

// checkOverride applies the contract's bounds on top of experiment.ParseOverride (unknown fields
// refused, a path must be absolute, an override must change something) and returns it normalized.
func checkOverride(raw json.RawMessage) (experiment.Override, error) {
	if len(raw) > maxOverrideBytes {
		return experiment.Override{}, fmt.Errorf("%w: request_override is larger than %d bytes", ErrInvalid, maxOverrideBytes)
	}
	o, err := experiment.ParseOverride(raw)
	if err != nil {
		return o, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(o.Path) > maxPath || len(o.Headers) > maxHeaders {
		return o, fmt.Errorf("%w: request_override path or headers are over the limits", ErrInvalid)
	}
	for k, v := range o.Headers {
		if len(v) > maxHeaderValue || strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return o, fmt.Errorf("%w: header %q is not allowed", ErrInvalid, k)
		}
	}
	return o, nil
}

// Compare decides a branch's run against the incident's strict signature (A33.4, A33.16).
// expected must already name the commit the branch ran on. The decision is mechanical:
//   - an incomplete scenario, no observed outcome or an ambiguous match is NOT_RUN: never a claim;
//   - the strict signature matches: SAME_FAILURE;
//   - the failure is absent and the service answers without crashing: FAILURE_GONE;
//   - another crash, or a crash with different evidence: DIFFERENT_FAILURE.
func Compare(expected, observed replay.Signature, incomplete string) (Comparison, string) {
	if incomplete != "" {
		return NotRun, "the scenario did not finish: " + incomplete
	}
	if observed.OutcomeClass == "" {
		return NotRun, "no outcome was observed"
	}
	switch m := replay.Match(expected, observed); m.Status {
	case replay.Matched:
		return SameFailure, "the incident's strict failure signature occurs again"
	case replay.Ambiguous:
		return NotRun, "a failure of the same kind occurred, but the stack evidence is missing, so it cannot be told apart from the incident's"
	}
	if r := experiment.Evaluate(expected, observed, ""); r.Supported {
		return FailureGone, r.Reason
	}
	return DifferentFailure, "the branch fails differently from the incident: " + observed.OutcomeClass
}

// Service creates and lists branches.
type Service struct{ Pool *pgxpool.Pool }

// readyStates are the investigation states with a reproduced baseline and a manifest to depart
// from. Earlier states have no baseline yet; CANCELLING, CANCELLED, FAILED and INCONCLUSIVE ended
// without one.
var readyStates = map[string]bool{"ANALYZING": true, "GENERATING_PATCH": true, "VALIDATING": true, "COMPLETED": true, "UNRESOLVED": true}

// Create stores a branch and queues its replay in one transaction. The same delta again returns
// the existing branch (created false) and queues nothing, even at the limit. Concurrent requests
// for one investigation serialize on its row, so the limit holds.
func (s *Service) Create(ctx context.Context, projectID, investigationID string, req Request) (Branch, bool, error) {
	var out Branch
	created := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT i.status FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
			WHERE i.id = $1 AND inc.project_id = $2 FOR UPDATE OF i`, investigationID, projectID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("branch: load investigation: %w", err)
		}
		if !readyStates[status] {
			return fmt.Errorf("%w: it is %s", ErrNotReady, status)
		}
		var manifestID, fidelity, failing string
		err = tx.QueryRow(ctx, `SELECT id, fidelity, COALESCE(content->'source'->>'commit_sha', '') FROM replay_manifests
			WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`, investigationID).Scan(&manifestID, &fidelity, &failing)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: it has no manifest", ErrNotReady)
		}
		if err != nil {
			return fmt.Errorf("branch: load manifest: %w", err)
		}
		p, err := Prepare(req, failing)
		if err != nil {
			return err
		}
		existing, err := scanRows(ctx, tx, `WHERE investigation_id = $1 AND delta_hash = $2`, investigationID, p.Hash)
		if err != nil {
			return err
		}
		if len(existing) == 1 {
			out = existing[0]
			return nil
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE investigation_id = $1`, investigationID).Scan(&n); err != nil {
			return fmt.Errorf("branch: count: %w", err)
		}
		if n >= MaxPerInvestigation {
			return fmt.Errorf("%w (%d)", ErrLimit, MaxPerInvestigation)
		}
		id := storage.NewID("br")
		assumptions, err := json.Marshal(p.Assumptions)
		if err != nil {
			return fmt.Errorf("branch: assumptions: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO branches (id, investigation_id, parent_manifest_id, kind, label, delta, delta_hash, assumptions, fidelity)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, investigationID, manifestID, string(p.Kind), p.Label, p.Delta, p.Hash, assumptions, fidelity); err != nil {
			return fmt.Errorf("branch: insert: %w", err)
		}
		if _, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: investigationID, Type: JobType,
			Payload: map[string]string{"branch_id": id}, IdempotencyKey: JobType + ":" + id}); err != nil {
			return err
		}
		stored, err := scanRows(ctx, tx, `WHERE id = $1`, id)
		if err != nil || len(stored) != 1 {
			return fmt.Errorf("branch: read back: %v", err)
		}
		out, created = stored[0], true
		return nil
	})
	return out, created, err
}

// List returns the investigation's branches, oldest first.
func (s *Service) List(ctx context.Context, projectID, investigationID string) ([]Branch, error) {
	var ok bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, investigationID, projectID).Scan(&ok); err != nil {
		return nil, fmt.Errorf("branch: list: %w", err)
	}
	if !ok {
		return nil, ErrNotFound
	}
	return scanRows(ctx, s.Pool, `WHERE investigation_id = $1`, investigationID)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func scanRows(ctx context.Context, q querier, where string, args ...any) ([]Branch, error) {
	// The row stays QUEUED until its result is written, because every write is fenced by the job's
	// lease; the status shown follows the job: running while it runs, failed when it ran out.
	rows, err := q.Query(ctx, `SELECT id, investigation_id, kind, label, delta, delta_hash, assumptions,
		CASE WHEN status <> 'QUEUED' THEN status ELSE COALESCE((
			SELECT CASE j.status WHEN 'RUNNING' THEN 'RUNNING' WHEN 'FAILED' THEN 'FAILED' WHEN 'CANCELLED' THEN 'FAILED' ELSE 'QUEUED' END
			FROM jobs j WHERE j.job_type = '`+JobType+`' AND j.payload->>'branch_id' = branches.id ORDER BY j.created_at DESC LIMIT 1), 'QUEUED') END,
		result, fidelity, created_at, completed_at
		FROM branches `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("branch: query: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Branch, error) {
		b := Branch{Parent: "baseline"}
		var kind, status string
		var assumptions, result []byte
		if err := r.Scan(&b.ID, &b.InvestigationID, &kind, &b.Label, &b.Delta, &b.DeltaHash, &assumptions, &status, &result,
			&b.Fidelity, &b.CreatedAt, &b.CompletedAt); err != nil {
			return b, err
		}
		b.Kind, b.Status = Kind(kind), Status(status)
		if err := json.Unmarshal(assumptions, &b.Assumptions); err != nil {
			return b, fmt.Errorf("assumptions: %w", err)
		}
		if result != nil {
			b.Result = &Result{}
			if err := json.Unmarshal(result, b.Result); err != nil {
				return b, fmt.Errorf("result: %w", err)
			}
		}
		return b, nil
	})
	if err != nil {
		return nil, fmt.Errorf("branch: scan: %w", err)
	}
	return items, nil
}
