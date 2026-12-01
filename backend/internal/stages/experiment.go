package stages

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/experiment"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// JobExperiment runs the Detective's causal experiments (queued by Analyze).
const JobExperiment = "experiment"

// MaxCausalExperiments is the v1 budget (§33.15).
const MaxCausalExperiments = 3

// jobRun matches run IDs derived from a job: the job ID itself or <job>_<suffix>.
var jobRun = regexp.MustCompile(`^(job_[0-9a-f]{16})(_[a-z0-9]+)?$`)

type expRun struct {
	hypothesis string
	runID      string
	request    json.RawMessage
	result     experiment.Result
	signature  json.RawMessage
	class      string
	host       json.RawMessage
	outcome    json.RawMessage
	match      string
	expected   json.RawMessage
}

// Experiment runs causal experiments (roadmap J06, M4). For each hypothesis with a
// request_override (at most MaxCausalExperiments), the failing commit is replayed with only that
// change; experiment.Evaluate decides from trusted observations whether the hypothesis is
// EXPERIMENTALLY_SUPPORTED. Hypotheses without a runnable experiment keep their status.
func (d *Deps) Experiment(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if st.Status != investigation.Analyzing {
		return worker.Result{}, worker.Permanent(fmt.Errorf("experiment job found investigation in %s", st.Status))
	}
	rows, err := d.Pool.Query(ctx, `SELECT hypothesis_key, experiment->'request_override' FROM hypotheses
		WHERE investigation_id = $1 AND experiment ? 'request_override' ORDER BY COALESCE(rank, 1000), hypothesis_key`, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	type planned struct {
		key string
		raw json.RawMessage
	}
	var plan []planned
	for rows.Next() {
		var p planned
		if err := rows.Scan(&p.key, &p.raw); err != nil {
			rows.Close()
			return worker.Result{}, err
		}
		plan = append(plan, p)
	}
	rows.Close()
	if len(plan) > MaxCausalExperiments {
		plan = plan[:MaxCausalExperiments]
	}

	var runs []expRun
	var manifestID string
	if len(plan) > 0 {
		reg, err := d.registration(st.Service)
		if err != nil {
			return worker.Result{}, worker.Permanent(err)
		}
		var content []byte
		if err := d.Pool.QueryRow(ctx, `SELECT id, content FROM replay_manifests WHERE investigation_id = $1
			ORDER BY manifest_version DESC LIMIT 1`, l.InvestigationID).Scan(&manifestID, &content); err != nil {
			return worker.Result{}, err
		}
		var m manifest.Manifest
		if err := json.Unmarshal(content, &m); err != nil {
			return worker.Result{}, worker.Permanent(err)
		}
		for i, p := range plan {
			r := expRun{hypothesis: p.key, runID: fmt.Sprintf("%s_h%d", l.JobID, i+1)}
			o, err := experiment.ParseOverride(p.raw)
			if err != nil {
				r.result = experiment.Result{Reason: err.Error()}
				runs = append(runs, r)
				continue
			}
			sc, err := d.Scenario(m, l)
			if err != nil {
				return worker.Result{}, worker.Permanent(err)
			}
			fi := len(sc.Steps) - 1
			for j, s := range sc.Steps {
				if s.ID == sc.FailingStep {
					fi = j
				}
			}
			if sc.Steps[fi].Request, err = experiment.Apply(sc.Steps[fi].Request, o); err != nil {
				r.result = experiment.Result{Reason: err.Error()}
				runs = append(runs, r)
				continue
			}
			for j := range sc.Steps {
				sc.Steps[j].Request.RequestID = fmt.Sprintf("req_%s_%s", r.runID, sc.Steps[j].ID)
			}
			r.request, _ = json.Marshal(sc.Steps[fi].Request)
			out, err := d.Engine.ReplayScenario(ctx, reg, m.Source.CommitSHA, nil, r.runID, int(l.Token), sc)
			if err != nil {
				return worker.Result{}, err // infrastructure: retried, never a result
			}
			r.result = experiment.Evaluate(m.ExpectedFailure.StrictSignature, out.Signature, out.Incomplete)
			r.match = replay.Match(m.ExpectedFailure.StrictSignature, out.Signature).Status
			if out.Incomplete != "" {
				r.match = replay.Ambiguous
			}
			if r.signature, err = json.Marshal(out.Signature); err != nil {
				return worker.Result{}, fmt.Errorf("experiment signature: %w", err)
			}
			r.class = nonEmpty(out.Signature.OutcomeClass, "NONE")
			if r.host, err = json.Marshal(out.Host); err != nil {
				return worker.Result{}, fmt.Errorf("experiment host report: %w", err)
			}
			if r.outcome, err = runOutcome(out, map[string]any{"incomplete": out.Incomplete, "experiment": r.result,
				"hypothesis": r.hypothesis, "request": json.RawMessage(r.request)}); err != nil {
				return worker.Result{}, err
			}
			if r.expected, err = json.Marshal(m.ExpectedFailure.StrictSignature); err != nil {
				return worker.Result{}, fmt.Errorf("expected signature: %w", err)
			}
			runs = append(runs, r)
		}
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		for _, r := range runs {
			status := "NOT_RUN"
			if r.signature != nil {
				runID := storage.NewID("run")
				if _, err := tx.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, outcome, resource_usage, completed_at)
					VALUES ($1, $2, $3, 'CAUSAL_EXPERIMENT', 'COMPLETED', $4, $5, $6, $7, now())`,
					runID, manifestID, int(l.Token), l.WorkerID, l.Token, r.outcome, r.host); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, failure_signature, reproduction_status)
					VALUES ($1, $2, $3, $4, $5, $4, $6)`, storage.NewID("rr"), runID, r.expected, r.signature, r.class, r.match); err != nil {
					return err
				}
				status = "NOT_SUPPORTED"
				if r.result.Supported {
					status = "EXPERIMENTALLY_SUPPORTED"
					if _, err := tx.Exec(ctx, `UPDATE hypotheses SET status = 'EXPERIMENTALLY_SUPPORTED' WHERE investigation_id = $1 AND hypothesis_key = $2`,
						l.InvestigationID, r.hypothesis); err != nil {
						return err
					}
				}
			}
			entry := ledger.Entry{Source: "causal_experiment " + r.hypothesis, Expected: "original failure disappears", Observed: r.result.Reason, Result: ledger.Missing}
			if r.signature != nil {
				entry.Result, entry.Observed, entry.Digest = ledger.Fail, r.class+": "+r.result.Reason, storage.Digest(r.signature)
				if r.result.Supported {
					entry.Result = ledger.Pass
				}
			}
			if _, err := ledger.Append(ctx, tx, l.InvestigationID, entry); err != nil {
				return err
			}
			if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventReplayResult, map[string]any{
				"run_type": "CAUSAL_EXPERIMENT", "hypothesis": r.hypothesis, "result": status, "reason": r.result.Reason,
			}, "FRESH"); err != nil {
				return err
			}
		}
		// The previous-commit timeline next (J07); it hands over to the trial.
		if err := recordCausalConfidence(ctx, tx, l.InvestigationID); err != nil {
			return err
		}
		_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: l.InvestigationID, Type: JobCounterfactual,
			IdempotencyKey: JobCounterfactual + ":" + l.InvestigationID})
		return err
	}}, nil
}
