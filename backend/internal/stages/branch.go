package stages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/branch"
	"timemachine/backend/internal/experiment"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// JobBranch replays one branching timeline (queued by branch.Service.Create, P2-01).
const JobBranch = branch.JobType

// branchRow is a branch and the manifest it departs from.
type branchRow struct {
	id, label, manifestID, invStatus, service string
	kind                                      branch.Kind
	delta                                     json.RawMessage
	status                                    branch.Status
	content                                   []byte
}

// maxReason keeps a stored failure reason short; the full error is in the worker's log.
const maxReason = 300

// Branch replays the pinned scenario with exactly one factor changed (design A24.2). It is a side
// job: whatever happens, the investigation is left as it is. A deterministic problem and the last
// failed attempt both settle the branch as FAILED with the reason; an earlier infrastructure
// failure is retried. Every write is the job's completion transaction, fenced by its lease.
func (d *Deps) Branch(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	var payload struct {
		BranchID string `json:"branch_id"`
	}
	if err := json.Unmarshal(l.Payload, &payload); err != nil || payload.BranchID == "" {
		return worker.Result{}, worker.Permanent(errors.New("branch job without a branch_id"))
	}
	var b branchRow
	var kind, status string
	err := d.Pool.QueryRow(ctx, `SELECT b.id, b.label, b.kind, b.delta, b.status, b.parent_manifest_id, m.content, i.status, svc.name
		FROM branches b JOIN replay_manifests m ON m.id = b.parent_manifest_id
		JOIN investigations i ON i.id = b.investigation_id
		JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		WHERE b.id = $1 AND b.investigation_id = $2`, payload.BranchID, l.InvestigationID).
		Scan(&b.id, &b.label, &kind, &b.delta, &status, &b.manifestID, &b.content, &b.invStatus, &b.service)
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.Result{}, worker.Permanent(fmt.Errorf("branch %s of investigation %s not found", payload.BranchID, l.InvestigationID))
	}
	if err != nil {
		return worker.Result{}, err
	}
	b.kind, b.status = branch.Kind(kind), branch.Status(status)
	if b.status != branch.Queued {
		return worker.Result{}, nil // settled already
	}
	if b.invStatus == string(investigation.Cancelling) || b.invStatus == string(investigation.Cancelled) {
		return d.settleBranch(l, b, branch.Failed, branch.Result{Comparison: branch.NotRun, Reason: "the investigation was cancelled"}, nil), nil
	}
	res, err := d.replayBranch(ctx, l, b)
	if err != nil && l.Attempts >= l.MaxAttempts {
		reason := "the replay could not run: " + err.Error()
		if len(reason) > maxReason {
			reason = reason[:maxReason]
		}
		return d.settleBranch(l, b, branch.Failed, branch.Result{Comparison: branch.NotRun, Reason: reason}, nil), nil
	}
	return res, err
}

func (d *Deps) replayBranch(ctx context.Context, l *queue.Lease, b branchRow) (worker.Result, error) {
	failed := func(reason string) (worker.Result, error) {
		return d.settleBranch(l, b, branch.Failed, branch.Result{Comparison: branch.NotRun, Reason: reason}, nil), nil
	}
	var m manifest.Manifest
	if err := json.Unmarshal(b.content, &m); err != nil {
		return failed("the manifest cannot be read: " + err.Error())
	}
	reg, err := d.registration(b.service)
	if err != nil {
		return failed(err.Error())
	}
	commit := m.Source.CommitSHA
	var override *experiment.Override
	switch b.kind {
	case branch.KindCommit:
		var delta struct {
			CommitSHA string `json:"commit_sha"`
		}
		if err := json.Unmarshal(b.delta, &delta); err != nil || delta.CommitSHA == "" {
			return failed("the branch has no commit")
		}
		reason, err := branch.Compatibility(ctx, filepath.Join(d.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath)),
			reg.Database.MigrationsDir, m.Source.CommitSHA, delta.CommitSHA)
		if err != nil {
			return worker.Result{}, err // the repository was unreadable: retried, never a result
		}
		if reason != "" {
			return d.settleBranch(l, b, branch.Incompatible, branch.Result{Comparison: branch.NotRun, Reason: reason, CommitSHA: delta.CommitSHA}, nil), nil
		}
		commit = delta.CommitSHA
	case branch.KindRequestOverride:
		var delta struct {
			RequestOverride json.RawMessage `json:"request_override"`
		}
		if err := json.Unmarshal(b.delta, &delta); err != nil {
			return failed("the branch has no request_override")
		}
		o, err := experiment.ParseOverride(delta.RequestOverride)
		if err != nil {
			return failed(err.Error())
		}
		override = &o
	default:
		return failed("unknown branch kind " + string(b.kind))
	}

	sc, err := d.Scenario(m, l)
	if err != nil {
		return failed("the scenario cannot be built: " + err.Error())
	}
	failing := len(sc.Steps) - 1
	for i, s := range sc.Steps {
		if s.ID == sc.FailingStep {
			failing = i
		}
	}
	if override != nil {
		if sc.Steps[failing].Request, err = experiment.Apply(sc.Steps[failing].Request, *override); err != nil {
			return failed(err.Error())
		}
	}
	runID := l.JobID + "_br"
	for i := range sc.Steps {
		sc.Steps[i].Request.RequestID = fmt.Sprintf("req_%s_%s", runID, sc.Steps[i].ID)
	}
	out, err := d.replayer().ReplayScenario(ctx, reg, commit, nil, runID, int(l.Token), sc)
	if err != nil {
		return worker.Result{}, err // infrastructure: retried, never a result
	}

	// Compared with the incident's strict signature on the commit that ran.
	expected := m.ExpectedFailure.StrictSignature
	expected.CommitSHA = commit
	comparison, reason := branch.Compare(expected, out.Signature, out.Incomplete)
	res := branch.Result{Comparison: comparison, Reason: reason, OutcomeClass: out.Signature.OutcomeClass, RunID: storage.NewID("run"), CommitSHA: commit}
	for _, s := range out.Steps {
		if s.ID == sc.FailingStep {
			res.HTTPStatus = s.Observation.Status
		}
	}
	match := replay.Match(expected, out.Signature).Status
	if out.Incomplete != "" {
		match = replay.Ambiguous
	}
	run := &branchRun{id: res.RunID, commit: commit, class: nonEmpty(out.Signature.OutcomeClass, "NONE"), match: match}
	if run.signature, err = json.Marshal(out.Signature); err != nil {
		return worker.Result{}, fmt.Errorf("branch signature: %w", err)
	}
	res.SignatureHash = storage.Digest(run.signature)
	if run.expected, err = json.Marshal(expected); err != nil {
		return worker.Result{}, fmt.Errorf("branch expected signature: %w", err)
	}
	if run.host, err = json.Marshal(out.Host); err != nil {
		return worker.Result{}, fmt.Errorf("branch host report: %w", err)
	}
	if run.outcome, err = runOutcome(out, map[string]any{"incomplete": out.Incomplete, "branch_id": b.id, "kind": b.kind, "delta": json.RawMessage(b.delta)}); err != nil {
		return worker.Result{}, err
	}
	return d.settleBranch(l, b, branch.Completed, res, run), nil
}

// branchRun is the sandbox run a branch's replay leaves behind.
type branchRun struct {
	id, commit, class, match           string
	signature, expected, host, outcome []byte
}

// settleBranch writes the branch's end state, its run (if any), a ledger entry and a progress
// event in the job's completion transaction. It never moves the investigation.
func (d *Deps) settleBranch(l *queue.Lease, b branchRow, status branch.Status, res branch.Result, run *branchRun) worker.Result {
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		runRef := any(nil)
		if run != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, commit_sha, outcome, resource_usage, completed_at)
				VALUES ($1, $2, $3, 'BRANCH', 'COMPLETED', $4, $5, $6, $7, $8, now())`,
				run.id, b.manifestID, int(l.Token), l.WorkerID, l.Token, run.commit, run.outcome, run.host); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, failure_signature, reproduction_status)
				VALUES ($1, $2, $3, $4, $5, $4, $6)`, storage.NewID("rr"), run.id, run.expected, run.signature, run.class, run.match); err != nil {
				return err
			}
			runRef = run.id
		}
		stored, err := json.Marshal(res)
		if err != nil {
			return fmt.Errorf("branch result: %w", err)
		}
		tag, err := tx.Exec(ctx, `UPDATE branches SET status = $2, result = $3, sandbox_run_id = $4, completed_at = now()
			WHERE id = $1 AND status = 'QUEUED'`, b.id, string(status), stored, runRef)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("branch %s was settled by another job", b.id)
		}
		entry := ledger.Entry{Source: "branch " + b.id, Expected: "one factor changed: " + string(b.kind), Observed: string(res.Comparison) + ": " + res.Reason, Result: ledger.Info}
		if run != nil {
			entry.RunID, entry.Digest = run.id, res.SignatureHash
		}
		if _, err := ledger.Append(ctx, tx, l.InvestigationID, entry); err != nil {
			return err
		}
		_, err = investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventReplayResult, map[string]any{
			"run_type": "BRANCH", "branch_id": b.id, "kind": b.kind, "label": b.label, "status": status,
			"comparison": res.Comparison, "reason": res.Reason, "commit": res.CommitSHA,
		}, "FRESH")
		return err
	}}
}
