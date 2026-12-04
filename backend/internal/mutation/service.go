package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// MaxRuns bounds the sandbox time one investigation can ask for: 3 runs of 6 mutants.
const MaxRuns = 3

// Run statuses (contract MutationRun.status).
const (
	StatusRunning   = "RUNNING"
	StatusCompleted = "COMPLETED"
	StatusFailed    = "FAILED"
)

// Baseline values of a Result.
const (
	BaselinePassed = "PASSED"
	BaselineFailed = "FAILED"
)

// Errors.
var (
	ErrNotFound = errors.New("mutation: investigation not found")
	// ErrNotProven means there is no PROVEN attempt with an applied patch to derive mutants from, or
	// the investigation is being cancelled.
	ErrNotProven = errors.New("mutation: the investigation's latest verdict is not PROVEN with an applied patch")
	ErrRunning   = errors.New("mutation: a mutation run is already running for this investigation")
	ErrLimit     = errors.New("mutation: the investigation has reached its limit of mutation runs")
	ErrInvalid   = errors.New("mutation: invalid request")
)

// Result is the stored report of a completed run.
type Result struct {
	Baseline       string         `json:"baseline"` // PASSED or FAILED: did the proven patch pass every visible case
	BaselineDetail string         `json:"baseline_detail,omitempty"`
	Mutants        []MutantResult `json:"mutants"`
	Summary        Summary        `json:"summary"`
}

// Run is one mutation-testing run as a caller sees it.
type Run struct {
	ID, InvestigationID, PatchID, VerdictID string
	MaxMutants                              int
	Status                                  string
	Error                                   string
	Result                                  *Result
	CreatedAt                               time.Time
	CompletedAt                             *time.Time
}

// Service starts and lists runs.
type Service struct{ Pool *pgxpool.Pool }

type jobPayload struct {
	RunID string `json:"run_id"`
}

// Payload reads a job's payload; ok is false for anything but a run ID.
func Payload(raw []byte) (runID string, ok bool) {
	var p jobPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.RunID == "" {
		return "", false
	}
	return p.RunID, true
}

// Start creates a run and queues its one job, in one transaction. maxMutants 0 means MaxMutants.
// The investigation row is locked, so concurrent requests cannot start two runs or pass the limit.
// Nothing about the investigation, its verdicts or its ledger changes.
func (s *Service) Start(ctx context.Context, projectID, investigationID, requestedBy string, maxMutants int) (Run, error) {
	if maxMutants == 0 {
		maxMutants = MaxMutants
	}
	if maxMutants < 1 || maxMutants > MaxMutants {
		return Run{}, fmt.Errorf("%w: max_mutants %d, want 1 to %d", ErrInvalid, maxMutants, MaxMutants)
	}
	var out Run
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT i.status FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
			WHERE i.id = $1 AND inc.project_id = $2 FOR UPDATE OF i`, investigationID, projectID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("mutation: load investigation: %w", err)
		}
		if status == string(investigation.Cancelling) || status == string(investigation.Cancelled) {
			return fmt.Errorf("%w: it is %s", ErrNotProven, status)
		}
		var verdictID, verdict string
		var attempt int
		err = tx.QueryRow(ctx, `SELECT id, verdict, attempt_number FROM verdicts WHERE investigation_id = $1
			ORDER BY attempt_number DESC LIMIT 1`, investigationID).Scan(&verdictID, &verdict, &attempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: no verdict yet", ErrNotProven)
		}
		if err != nil {
			return fmt.Errorf("mutation: load verdict: %w", err)
		}
		if verdict != "PROVEN" {
			return fmt.Errorf("%w: it is %s", ErrNotProven, verdict)
		}
		var patchID string
		err = tx.QueryRow(ctx, `SELECT id FROM patches WHERE investigation_id = $1 AND attempt_number = $2 AND status IN ('APPLIED', 'VERIFIED')`,
			investigationID, attempt).Scan(&patchID)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: attempt %d has no applied patch", ErrNotProven, attempt)
		}
		if err != nil {
			return fmt.Errorf("mutation: load patch: %w", err)
		}

		// A run whose job spent its attempts without a result is closed now, so it cannot block the next.
		existing, err := load(ctx, tx, `WHERE r.investigation_id = $2`, investigationID)
		if err != nil {
			return err
		}
		for _, r := range existing {
			if r.stored == StatusRunning && r.Status == StatusFailed {
				if _, err := tx.Exec(ctx, `UPDATE mutation_runs SET status = 'FAILED', error = $2, completed_at = now() WHERE id = $1 AND status = 'RUNNING'`,
					r.ID, r.Error); err != nil {
					return fmt.Errorf("mutation: close failed run: %w", err)
				}
				continue
			}
			if r.stored == StatusRunning {
				return ErrRunning
			}
		}
		if len(existing) >= MaxRuns {
			return fmt.Errorf("%w (%d)", ErrLimit, MaxRuns)
		}
		id := storage.NewID("mut")
		if _, err := tx.Exec(ctx, `INSERT INTO mutation_runs (id, investigation_id, patch_id, verdict_id, requested_by, max_mutants)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, investigationID, patchID, verdictID, requestedBy, maxMutants); err != nil {
			return fmt.Errorf("mutation: insert: %w", err)
		}
		if _, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: investigationID, Type: queue.JobMutation,
			Payload: jobPayload{RunID: id}, IdempotencyKey: JobKey(id)}); err != nil {
			return err
		}
		stored, err := load(ctx, tx, `WHERE r.id = $2`, id)
		if err != nil || len(stored) != 1 {
			return fmt.Errorf("mutation: read back: %v", err)
		}
		out = stored[0].Run
		return nil
	})
	return out, err
}

// JobKey is the idempotency key of a run's job.
func JobKey(runID string) string { return queue.JobMutation + ":" + runID }

// List returns the investigation's runs, oldest first.
func (s *Service) List(ctx context.Context, projectID, investigationID string) ([]Run, error) {
	var ok bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, investigationID, projectID).Scan(&ok); err != nil {
		return nil, fmt.Errorf("mutation: list: %w", err)
	}
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := load(ctx, s.Pool, `WHERE r.investigation_id = $2`, investigationID)
	if err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Run)
	}
	return out, nil
}

type loaded struct {
	Run
	stored string
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// load reads runs. A run still RUNNING in its row whose job FAILED or was CANCELLED is shown FAILED,
// with the job's last error.
func load(ctx context.Context, q querier, where string, args ...any) ([]loaded, error) {
	rows, err := q.Query(ctx, `SELECT r.id, r.investigation_id, r.patch_id, r.verdict_id, r.max_mutants, r.status, r.result, COALESCE(r.error, ''),
			COALESCE(CASE WHEN j.status IN ('FAILED', 'CANCELLED') THEN COALESCE(j.last_error, 'the job ' || lower(j.status)) END, ''),
			r.created_at, r.completed_at
		FROM mutation_runs r LEFT JOIN jobs j ON j.idempotency_key = $1 || ':' || r.id `+where+` ORDER BY r.created_at, r.id`, append([]any{queue.JobMutation}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("mutation: query: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (loaded, error) {
		var l loaded
		var result []byte
		var jobError string
		if err := r.Scan(&l.ID, &l.InvestigationID, &l.PatchID, &l.VerdictID, &l.MaxMutants, &l.stored, &result, &l.Error, &jobError, &l.CreatedAt, &l.CompletedAt); err != nil {
			return l, err
		}
		l.Status = l.stored
		if l.stored == StatusRunning && jobError != "" {
			l.Status, l.Error = StatusFailed, jobError
		}
		if result != nil {
			l.Result = &Result{}
			if err := json.Unmarshal(result, l.Result); err != nil {
				return l, fmt.Errorf("result: %w", err)
			}
		}
		return l, nil
	})
	if err != nil {
		return nil, fmt.Errorf("mutation: scan: %w", err)
	}
	return out, nil
}
