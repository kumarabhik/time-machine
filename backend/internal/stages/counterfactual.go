package stages

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/experiment"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// JobCounterfactual replays the scenario on the previous commit (queued by Experiment).
const JobCounterfactual = "counterfactual"

// Counterfactual results (§33.16).
const (
	PreviousPasses       = "PREVIOUS_COMMIT_PASSES"       // supports a code regression; does not by itself identify the defect
	PreviousFailsSame    = "PREVIOUS_COMMIT_FAILS_SAME"   // the defect predates the failing commit
	PreviousFailsOther   = "PREVIOUS_COMMIT_FAILS_OTHER"  // a different failure: no conclusion
	PreviousIncompatible = "PREVIOUS_COMMIT_INCOMPATIBLE" // migrations differ: the fixture does not apply, not run
	PreviousUnavailable  = "PREVIOUS_COMMIT_UNAVAILABLE"  // no previous commit known
)

// Counterfactual runs the previous-commit timeline (§33.16, roadmap J07, M5). Only one factor
// changes: the code. The same scenario, fixture, seed and frozen clock run on the previous commit,
// and only when its migrations are identical (otherwise the fixture would not apply and the
// comparison would change two factors).
func (d *Deps) Counterfactual(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if st.Status != investigation.Analyzing {
		return worker.Result{}, worker.Permanent(fmt.Errorf("counterfactual job found investigation in %s", st.Status))
	}
	reg, err := d.registration(st.Service)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	var manifestID string
	var content []byte
	if err := d.Pool.QueryRow(ctx, `SELECT id, content FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, l.InvestigationID).Scan(&manifestID, &content); err != nil {
		return worker.Result{}, err
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return worker.Result{}, worker.Permanent(err)
	}

	prev := m.Source.PreviousCommitSHA
	result, reason := PreviousUnavailable, "the previous commit is unknown (commit history not imported)"
	var run *expRun
	if prev != "" {
		repo := filepath.Join(d.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
		dir := reg.Database.MigrationsDir
		a, errA := repository.TreeDigest(ctx, repo, m.Source.CommitSHA, dir)
		b, errB := repository.TreeDigest(ctx, repo, prev, dir)
		switch {
		case errA != nil || errB != nil:
			return worker.Result{}, fmt.Errorf("migration digests: %v %v", errA, errB)
		case a != b:
			result, reason = PreviousIncompatible, fmt.Sprintf("%s differs between %s and %s", dir, prev[:12], m.Source.CommitSHA[:12])
		default:
			sc, err := d.Scenario(m, l)
			if err != nil {
				return worker.Result{}, worker.Permanent(err)
			}
			runID := l.JobID + "_prev"
			for j := range sc.Steps {
				sc.Steps[j].Request.RequestID = fmt.Sprintf("req_%s_%s", runID, sc.Steps[j].ID)
			}
			out, err := d.Engine.ReplayScenario(ctx, reg, prev, nil, runID, int(l.Token), sc)
			if err != nil {
				return worker.Result{}, err // infrastructure: retried
			}
			// Same failure = the incident's signature with only the commit swapped.
			expected := m.ExpectedFailure.StrictSignature
			expected.CommitSHA = prev
			ev := experiment.Evaluate(expected, out.Signature, out.Incomplete)
			match := replay.Match(expected, out.Signature).Status
			switch {
			case ev.Supported:
				result = PreviousPasses
			case match == replay.Matched:
				result = PreviousFailsSame
			default:
				result = PreviousFailsOther
			}
			reason = ev.Reason
			r := expRun{runID: runID, class: nonEmpty(out.Signature.OutcomeClass, "NONE"), match: match}
			if r.signature, err = json.Marshal(out.Signature); err != nil {
				return worker.Result{}, fmt.Errorf("counterfactual signature: %w", err)
			}
			if r.expected, err = json.Marshal(expected); err != nil {
				return worker.Result{}, fmt.Errorf("expected signature: %w", err)
			}
			if r.host, err = json.Marshal(out.Host); err != nil {
				return worker.Result{}, fmt.Errorf("counterfactual host report: %w", err)
			}
			if r.outcome, err = runOutcome(out, map[string]any{"incomplete": out.Incomplete, "commit": prev, "result": result}); err != nil {
				return worker.Result{}, err
			}
			run = &r
		}
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if run != nil {
			id := storage.NewID("run")
			if _, err := tx.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, commit_sha, outcome, resource_usage, completed_at)
				VALUES ($1, $2, $3, 'PREVIOUS_COMMIT', 'COMPLETED', $4, $5, $6, $7, $8, now())`,
				id, manifestID, int(l.Token), l.WorkerID, l.Token, prev, run.outcome, run.host); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, failure_signature, reproduction_status)
				VALUES ($1, $2, $3, $4, $5, $4, $6)`, storage.NewID("rr"), id, run.expected, run.signature, run.class, run.match); err != nil {
				return err
			}
		}
		cf := ledger.Entry{Source: "counterfactual_previous_commit", Expected: "only the code differs", Observed: result + ": " + reason, Result: ledger.Info}
		if run != nil {
			cf.Digest = storage.Digest(run.signature)
		}
		if _, err := ledger.Append(ctx, tx, l.InvestigationID, cf); err != nil {
			return err
		}
		if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventReplayResult, map[string]any{
			"run_type": "PREVIOUS_COMMIT", "commit": prev, "failing_commit": m.Source.CommitSHA, "result": result, "reason": reason,
			"controlled": []string{"scenario", "fixture", "rng_seed", "frozen_time", "mocks"}, "changed": "code",
		}, "FRESH"); err != nil {
			return err
		}
		return d.handOver(ctx, tx, l.InvestigationID, st.Version)
	}}, nil
}

// handOver ends the analysis: to the trial when it is installed, otherwise ANALYZING with a note.
func (d *Deps) handOver(ctx context.Context, tx pgx.Tx, id string, version int) error {
	if d.TrialInstalled {
		if _, err := investigation.Move(ctx, tx, id, investigation.Analyzing, investigation.GeneratingPatch, version, ""); err != nil {
			return err
		}
		_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: id, Type: JobTrial, IdempotencyKey: JobTrial + ":" + id})
		return err
	}
	_, err := investigation.AppendEvent(ctx, tx, id, investigation.EventStatus, map[string]any{
		"to": investigation.Analyzing, "note": "analysis recorded; the trial stage is not installed yet",
	}, "")
	return err
}
