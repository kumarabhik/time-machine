package reprotrial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// Bounds (contract StartReproductionTrialRequest).
const (
	MinRuns     = 2
	MaxRuns     = 10
	DefaultRuns = 5
	// MaxTrials bounds the sandbox time one investigation can ask for: 3 trials of 10 runs.
	MaxTrials = 3
)

// Trial statuses (contract ReproductionTrial.status).
const (
	StatusRunning   = "RUNNING"
	StatusCompleted = "COMPLETED"
)

// Errors.
var (
	ErrNotFound = errors.New("reprotrial: investigation not found")
	// ErrNotReady means there is nothing to repeat: no manifest, no baseline attempted yet, or the
	// investigation is being cancelled.
	ErrNotReady = errors.New("reprotrial: the investigation has no baseline replay to repeat")
	ErrRunning  = errors.New("reprotrial: a reproduction trial is already running for this investigation")
	ErrLimit    = errors.New("reprotrial: the investigation has reached its limit of reproduction trials")
	ErrInvalid  = errors.New("reprotrial: invalid request")
)

// Run is one run of a trial as a caller sees it.
type Run struct {
	No            int
	Status        RunStatus
	Reason        string
	OutcomeClass  string
	SignatureHash string
	DurationMS    int64
}

// Trial is one reproduction trial.
type Trial struct {
	ID, InvestigationID string
	Status              string
	RunsRequested       int
	Runs                []Run
	Summary             *Summary
	CreatedAt           time.Time
	CompletedAt         *time.Time
}

// Service starts and lists trials.
type Service struct{ Pool *pgxpool.Pool }

// Start creates a trial and queues one job per run, in one transaction. runs 0 means DefaultRuns.
// The investigation row is locked, so concurrent requests cannot start two trials or pass the limit.
// Nothing about the investigation changes.
func (s *Service) Start(ctx context.Context, projectID, investigationID, requestedBy string, runs int) (Trial, error) {
	if runs == 0 {
		runs = DefaultRuns
	}
	if runs < MinRuns || runs > MaxRuns {
		return Trial{}, fmt.Errorf("%w: runs %d, want %d to %d", ErrInvalid, runs, MinRuns, MaxRuns)
	}
	var out Trial
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var status, repro string
		err := tx.QueryRow(ctx, `SELECT i.status, i.reproduction_status FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
			WHERE i.id = $1 AND inc.project_id = $2 FOR UPDATE OF i`, investigationID, projectID).Scan(&status, &repro)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("reprotrial: load investigation: %w", err)
		}
		switch {
		case status == string(investigation.Cancelling) || status == string(investigation.Cancelled):
			return fmt.Errorf("%w: it is %s", ErrNotReady, status)
		case repro == "NOT_ATTEMPTED":
			return fmt.Errorf("%w: the baseline has not been replayed yet", ErrNotReady)
		}
		var manifestID string
		err = tx.QueryRow(ctx, `SELECT id FROM replay_manifests WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`,
			investigationID).Scan(&manifestID)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: it has no manifest", ErrNotReady)
		}
		if err != nil {
			return fmt.Errorf("reprotrial: load manifest: %w", err)
		}
		// A trial whose runs all ended without a result (a worker lost on the last attempt) is
		// closed now, so it cannot block the next one.
		existing, err := load(ctx, tx, `WHERE investigation_id = $1`, investigationID)
		if err != nil {
			return err
		}
		for _, t := range existing {
			if t.stored == StatusRunning && t.Status == StatusCompleted {
				if err := complete(ctx, tx, investigationID, t.ID, t.Runs); err != nil {
					return err
				}
				continue
			}
			if t.stored == StatusRunning {
				return ErrRunning
			}
		}
		if len(existing) >= MaxTrials {
			return fmt.Errorf("%w (%d)", ErrLimit, MaxTrials)
		}
		id := storage.NewID("rt")
		if _, err := tx.Exec(ctx, `INSERT INTO reproduction_trials (id, investigation_id, manifest_id, requested_by, runs_requested)
			VALUES ($1, $2, $3, $4, $5)`, id, investigationID, manifestID, requestedBy, runs); err != nil {
			return fmt.Errorf("reprotrial: insert: %w", err)
		}
		for n := 1; n <= runs; n++ {
			if _, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: investigationID, Type: queue.JobReproTrial,
				Payload: jobPayload{TrialID: id, RunNo: n}, IdempotencyKey: fmt.Sprintf("%s:%s:%d", queue.JobReproTrial, id, n)}); err != nil {
				return err
			}
		}
		stored, err := load(ctx, tx, `WHERE id = $1`, id)
		if err != nil || len(stored) != 1 {
			return fmt.Errorf("reprotrial: read back: %v", err)
		}
		out = stored[0].Trial
		return nil
	})
	return out, err
}

// List returns the investigation's trials, oldest first.
func (s *Service) List(ctx context.Context, projectID, investigationID string) ([]Trial, error) {
	var ok bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, investigationID, projectID).Scan(&ok); err != nil {
		return nil, fmt.Errorf("reprotrial: list: %w", err)
	}
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := load(ctx, s.Pool, `WHERE investigation_id = $1`, investigationID)
	if err != nil {
		return nil, err
	}
	out := make([]Trial, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Trial)
	}
	return out, nil
}

type jobPayload struct {
	TrialID string `json:"trial_id"`
	RunNo   int    `json:"run_no"`
}

// loaded is a trial with the status stored in its row; Trial.Status may already be COMPLETED when
// every run is settled but the row was not closed yet.
type loaded struct {
	Trial
	stored string
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// load reads trials and their runs. A run with no row is QUEUED while its job may still run, and
// ERROR when its job ended without writing one. When every run is settled the trial is shown
// COMPLETED with its summary.
func load(ctx context.Context, q querier, where string, args ...any) ([]loaded, error) {
	rows, err := q.Query(ctx, `SELECT id, investigation_id, status, runs_requested, result, created_at, completed_at
		FROM reproduction_trials `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("reprotrial: query: %w", err)
	}
	trials, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (loaded, error) {
		var t loaded
		var result []byte
		if err := r.Scan(&t.ID, &t.InvestigationID, &t.stored, &t.RunsRequested, &result, &t.CreatedAt, &t.CompletedAt); err != nil {
			return t, err
		}
		t.Status = t.stored
		if result != nil {
			t.Summary = &Summary{}
			if err := json.Unmarshal(result, t.Summary); err != nil {
				return t, fmt.Errorf("result: %w", err)
			}
		}
		return t, nil
	})
	if err != nil {
		return nil, fmt.Errorf("reprotrial: scan: %w", err)
	}
	for i := range trials {
		if trials[i].Runs, err = loadRuns(ctx, q, trials[i].ID, trials[i].RunsRequested); err != nil {
			return nil, err
		}
		t := &trials[i]
		if t.stored == StatusRunning && settled(t.Runs) {
			t.Status = StatusCompleted
			sum := Summarize(statuses(t.Runs))
			t.Summary = &sum
		}
	}
	return trials, nil
}

func loadRuns(ctx context.Context, q querier, trialID string, requested int) ([]Run, error) {
	rows, err := q.Query(ctx, `SELECT n, COALESCE(r.status, CASE WHEN j.status IN ('FAILED', 'CANCELLED') THEN 'ERROR' ELSE 'QUEUED' END),
			COALESCE(r.reason, CASE WHEN j.status IN ('FAILED', 'CANCELLED') THEN 'the run''s job ended without a result: ' || COALESCE(j.last_error, j.status) ELSE '' END),
			COALESCE(r.outcome_class, ''), COALESCE(r.signature_hash, ''), COALESCE(r.duration_ms, 0)
		FROM generate_series(1, $2::int) n
		LEFT JOIN reproduction_trial_runs r ON r.trial_id = $1 AND r.run_no = n
		LEFT JOIN jobs j ON j.idempotency_key = $3 || ':' || $1 || ':' || n
		ORDER BY n`, trialID, requested, queue.JobReproTrial)
	if err != nil {
		return nil, fmt.Errorf("reprotrial: runs: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Run, error) {
		var run Run
		var status string
		err := r.Scan(&run.No, &status, &run.Reason, &run.OutcomeClass, &run.SignatureHash, &run.DurationMS)
		run.Status = RunStatus(status)
		return run, err
	})
}

func settled(runs []Run) bool {
	for _, r := range runs {
		if r.Status == Queued {
			return false
		}
	}
	return len(runs) > 0
}

func statuses(runs []Run) []RunStatus {
	out := make([]RunStatus, len(runs))
	for i, r := range runs {
		out[i] = r.Status
	}
	return out
}

// complete closes a settled trial: its summary, one INFO ledger entry and one progress event. It
// never touches the investigation's state, reproduction status or verdict.
func complete(ctx context.Context, tx pgx.Tx, investigationID, trialID string, runs []Run) error {
	sum := Summarize(statuses(runs))
	result, err := json.Marshal(sum)
	if err != nil {
		return fmt.Errorf("reprotrial: result: %w", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE reproduction_trials SET status = 'COMPLETED', result = $2, completed_at = now()
		WHERE id = $1 AND status = 'RUNNING'`, trialID, result)
	if err != nil {
		return fmt.Errorf("reprotrial: complete: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("reprotrial: trial %s was completed by another job", trialID)
	}
	digest, err := storage.CanonicalDigest(runs)
	if err != nil {
		return err
	}
	if _, err := ledger.Append(ctx, tx, investigationID, ledger.Entry{Source: "reproduction_trial " + trialID,
		Expected: "the incident's strict failure signature", Observed: sum.Statement, Digest: digest, Result: ledger.Info}); err != nil {
		return err
	}
	payload := map[string]any{"run_type": "REPRODUCTION_TRIAL", "trial_id": trialID, "classification": sum.Classification,
		"infrastructure_errors": sum.Errors, "statement": sum.Statement}
	if sum.Rate != nil {
		payload["reproduced"], payload["observed"] = sum.Rate.Reproduced, sum.Rate.Observed
	}
	_, err = investigation.AppendEvent(ctx, tx, investigationID, investigation.EventReplayResult, payload, "FRESH")
	return err
}
