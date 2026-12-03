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
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// Observation is what the trusted observers saw in one replay of the pinned baseline.
type Observation struct {
	Signature  replay.Signature
	Incomplete string // why the scenario stopped early; "" when it ran to the end
	Duration   time.Duration
}

// Replayer replays the pinned baseline scenario on the failing commit, in a fresh sandbox and
// database clone. runID belongs to the lease's job, so the sandbox reaper keeps it while the job
// runs.
type Replayer interface {
	Replay(ctx context.Context, reg project.Registration, m manifest.Manifest, l *queue.Lease, runID string) (Observation, error)
}

// Runner is the job handler: one job per run.
type Runner struct {
	Pool     *pgxpool.Pool
	Regs     []project.Registration
	Replayer Replayer
}

const maxReason = 300

type runRow struct {
	status                       RunStatus
	reason, class, signatureHash string
	durationMS                   int64
}

// Handle replays one run and records it. A run that is already recorded, or a finished trial, does
// nothing (a duplicate or stale job). An infrastructure error is retried while attempts remain; the
// last one, or a scenario the engine refuses, records the run as ERROR. Writes run in the job's
// completion transaction, after the queue's owner, fencing token and lease check.
func (r *Runner) Handle(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	var p jobPayload
	if err := json.Unmarshal(l.Payload, &p); err != nil || p.TrialID == "" || p.RunNo < 1 || p.RunNo > MaxRuns {
		return worker.Result{}, worker.Permanent(fmt.Errorf("reprotrial: bad job payload %s", l.Payload))
	}
	var status, invStatus, service string
	var content []byte
	var recorded bool
	err := r.Pool.QueryRow(ctx, `SELECT t.status, m.content, i.status, svc.name,
			EXISTS (SELECT 1 FROM reproduction_trial_runs WHERE trial_id = t.id AND run_no = $3)
		FROM reproduction_trials t JOIN replay_manifests m ON m.id = t.manifest_id
		JOIN investigations i ON i.id = t.investigation_id
		JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		WHERE t.id = $1 AND t.investigation_id = $2`, p.TrialID, l.InvestigationID, p.RunNo).Scan(&status, &content, &invStatus, &service, &recorded)
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.Result{}, worker.Permanent(fmt.Errorf("reprotrial: trial %s of %s not found", p.TrialID, l.InvestigationID))
	}
	if err != nil {
		return worker.Result{}, err
	}
	if status != StatusRunning || recorded {
		return worker.Result{}, nil
	}
	errored := func(reason string) worker.Result {
		if len(reason) > maxReason {
			reason = reason[:maxReason]
		}
		return r.record(l, p, runRow{status: Errored, reason: reason})
	}
	if invStatus == string(investigation.Cancelling) || invStatus == string(investigation.Cancelled) {
		return errored("the investigation was cancelled"), nil
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return errored("the manifest cannot be read: " + err.Error()), nil
	}
	reg, err := r.registration(service)
	if err != nil {
		return errored(err.Error()), nil
	}
	obs, err := r.Replayer.Replay(ctx, reg, m, l, l.JobID+"_rt")
	if err != nil {
		if errors.Is(err, replayengine.ErrScenario) || l.Attempts >= l.MaxAttempts {
			return errored("the replay could not run: " + err.Error()), nil
		}
		return worker.Result{}, err // infrastructure: retried, never a result
	}
	expected := m.ExpectedFailure.StrictSignature
	match := replay.Match(expected, obs.Signature)
	row := runRow{status: RunStatus(match.Status), class: obs.Signature.OutcomeClass, durationMS: obs.Duration.Milliseconds()}
	row.reason = "the incident's strict failure signature occurred"
	if match.Status != replay.Matched {
		row.reason = fmt.Sprint(match.Differences)
	}
	if obs.Incomplete != "" {
		row.status, row.reason = Ambiguous, "the scenario did not finish: "+obs.Incomplete
	}
	if len(row.reason) > maxReason {
		row.reason = row.reason[:maxReason]
	}
	sig, err := json.Marshal(obs.Signature)
	if err != nil {
		return worker.Result{}, fmt.Errorf("reprotrial: signature: %w", err)
	}
	row.signatureHash = storage.Digest(sig)
	return r.record(l, p, row), nil
}

func (r *Runner) registration(service string) (project.Registration, error) {
	for _, reg := range r.Regs {
		if reg.Service == service {
			return reg, nil
		}
	}
	return project.Registration{}, fmt.Errorf("no service registration for %q", service)
}

// record writes one run, and closes the trial when it was the last. The trial row is locked, so
// two runs finishing together see each other.
func (r *Runner) record(l *queue.Lease, p jobPayload, row runRow) worker.Result {
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM reproduction_trials WHERE id = $1 FOR UPDATE`, p.TrialID).Scan(&status); err != nil {
			return fmt.Errorf("reprotrial: lock trial: %w", err)
		}
		if status != StatusRunning {
			return nil
		}
		var class, hash any
		if row.class != "" {
			class = row.class
		}
		if row.signatureHash != "" {
			hash = row.signatureHash
		}
		if _, err := tx.Exec(ctx, `INSERT INTO reproduction_trial_runs (trial_id, run_no, status, reason, outcome_class, signature_hash, duration_ms, job_id, fencing_token)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (trial_id, run_no) DO NOTHING`,
			p.TrialID, p.RunNo, string(row.status), row.reason, class, hash, row.durationMS, l.JobID, l.Token); err != nil {
			return fmt.Errorf("reprotrial: record run: %w", err)
		}
		trials, err := load(ctx, tx, `WHERE id = $1`, p.TrialID)
		if err != nil || len(trials) != 1 {
			return fmt.Errorf("reprotrial: reload: %v", err)
		}
		t := trials[0]
		if !settledExcept(t.Runs, p.RunNo) {
			return nil
		}
		return complete(ctx, tx, l.InvestigationID, p.TrialID, t.Runs)
	}}
}

// settledExcept is settled, but the run being written is counted as settled even if its own job
// still reads as RUNNING in this transaction.
func settledExcept(runs []Run, current int) bool {
	for _, r := range runs {
		if r.Status == Queued && r.No != current {
			return false
		}
	}
	return len(runs) > 0
}

// EngineReplay adapts the stages' scenario and the replay engine (as the reproduce stage replays).
type EngineReplay struct {
	Scenario func(m manifest.Manifest, l *queue.Lease) (replayengine.Scenario, error)
	Engine   *replayengine.Engine
}

// Replay implements Replayer.
func (e EngineReplay) Replay(ctx context.Context, reg project.Registration, m manifest.Manifest, l *queue.Lease, runID string) (Observation, error) {
	if e.Scenario == nil || e.Engine == nil {
		return Observation{}, fmt.Errorf("%w: no replay engine configured", replayengine.ErrScenario)
	}
	sc, err := e.Scenario(m, l)
	if err != nil {
		return Observation{}, fmt.Errorf("%w: %v", replayengine.ErrScenario, err)
	}
	for j := range sc.Steps {
		sc.Steps[j].Request.RequestID = fmt.Sprintf("req_%s_%s", runID, sc.Steps[j].ID)
	}
	out, err := e.Engine.ReplayScenario(ctx, reg, m.Source.CommitSHA, nil, runID, int(l.Token), sc)
	if err != nil {
		return Observation{}, err
	}
	return Observation{Signature: out.Signature, Incomplete: out.Incomplete, Duration: out.Duration}, nil
}
