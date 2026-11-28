package stages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/runview"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// Reproduce runs the baseline replay of the latest manifest (§10.3, §33.4, roadmap W3) and
// records the strict-signature verdict on reproduction:
//   - MATCHED → ANALYZING (reproduce_and_repair) or COMPLETED (reproduce_only);
//   - MISMATCHED or AMBIGUOUS → INCONCLUSIVE ("no matching failure", §14.2).
//
// Infrastructure errors are returned, so the worker retries them; they never become a
// reproduction verdict (§32.9).
func (d *Deps) Reproduce(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if st.Status != investigation.Reproducing {
		return worker.Result{}, worker.Permanent(fmt.Errorf("reproduce job found investigation in %s", st.Status))
	}
	reg, err := d.registration(st.Service)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	var manifestID string
	var content []byte
	if err := d.Pool.QueryRow(ctx, `SELECT id, content FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, l.InvestigationID).Scan(&manifestID, &content); err != nil {
		return worker.Result{}, fmt.Errorf("load manifest: %w", err)
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("manifest: %w", err))
	}
	sc, err := d.Scenario(m, l)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}

	expected := m.ExpectedFailure.StrictSignature
	out, err := d.Engine.ReplayScenario(ctx, reg, m.Source.CommitSHA, nil, l.JobID, int(l.Token), sc)
	if err != nil {
		return worker.Result{}, err // infrastructure: retried by the worker, never a verdict
	}
	match := replay.Match(expected, out.Signature)
	if out.Incomplete != "" {
		match = replay.Result{Status: replay.Ambiguous, Differences: []string{"scenario incomplete: " + out.Incomplete}}
	}

	runID := storage.NewID("run")
	observed, err := json.Marshal(out.Signature)
	if err != nil {
		return worker.Result{}, fmt.Errorf("baseline signature: %w", err)
	}
	expectedJSON, err := json.Marshal(expected)
	if err != nil {
		return worker.Result{}, fmt.Errorf("expected signature: %w", err)
	}
	outcome, err := runOutcome(out, map[string]any{"incomplete": out.Incomplete, "match": match,
		"timings": out.Timings, "warm_clone": out.WarmClone, "image": out.Image.Tag})
	if err != nil {
		return worker.Result{}, err
	}
	usage, err := json.Marshal(out.Host)
	if err != nil {
		return worker.Result{}, fmt.Errorf("baseline host report: %w", err)
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token,
			commit_sha, outcome, resource_usage, started_at, completed_at)
			VALUES ($1, $2, $3, 'BASELINE', 'COMPLETED', $4, $5, $6, $7, $8, now() - $9::interval, now())`,
			runID, manifestID, int(l.Token), l.WorkerID, l.Token, m.Source.CommitSHA, outcome, usage,
			fmt.Sprintf("%d milliseconds", out.Duration.Milliseconds())); err != nil {
			return fmt.Errorf("record sandbox run: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class,
			failure_signature, reproduction_status) VALUES ($1, $2, $3, $4, $5, $4, $6)`,
			storage.NewID("rr"), runID, expectedJSON, observed, nonEmpty(out.Signature.OutcomeClass, "NONE"), match.Status); err != nil {
			return fmt.Errorf("record replay result: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE investigations SET reproduction_status = $2 WHERE id = $1`, l.InvestigationID, match.Status); err != nil {
			return err
		}
		res := ledger.Fail
		if match.Status == replay.Matched {
			res = ledger.Pass
		}
		if _, err := ledger.Append(ctx, tx, l.InvestigationID, ledger.Entry{
			Source: "baseline_observation (" + match.Status + ")", Expected: expected.OutcomeClass + " " + expected.ErrorType,
			Observed: out.Signature.OutcomeClass + " " + out.Signature.ErrorType, RunID: runID, Digest: storage.Digest(observed), Result: res,
		}); err != nil {
			return err
		}
		if _, err := investigation.AppendEvent(ctx, tx, l.InvestigationID, investigation.EventReplayResult, map[string]any{
			"run_type": "BASELINE", "sandbox_run_id": runID, "reproduction_status": match.Status, "differences": match.Differences,
			"signature": out.Signature, "duration_ms": out.Duration.Milliseconds(),
		}, "FRESH"); err != nil {
			return err
		}
		next := investigation.Inconclusive
		reason := "no matching failure: " + fmt.Sprint(match.Differences)
		if match.Status == replay.Matched {
			next, reason = investigation.Analyzing, ""
			if st.Mode == "reproduce_only" {
				next = investigation.Completed
			}
		}
		if _, err := investigation.Move(ctx, tx, l.InvestigationID, investigation.Reproducing, next, st.Version, reason); err != nil {
			return err
		}
		if next == investigation.Analyzing {
			_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: l.InvestigationID, Type: JobAnalyze,
				IdempotencyKey: JobAnalyze + ":" + l.InvestigationID})
			return err
		}
		return nil
	}}, nil
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// runOutcome is a stored run outcome: the observers' view (runview: steps, duration, row changes
// at the last step, mock counts) plus the stage's own keys, which may not replace an observer's
// field. Stage runs are of historical code, never holdouts, so nothing is sealed (Q04, U05).
func runOutcome(out replayengine.ScenarioOutcome, extra map[string]any) ([]byte, error) {
	b, err := json.Marshal(runview.Of(out, false))
	if err != nil {
		return nil, fmt.Errorf("stages: run outcome: %w", err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("stages: run outcome: %w", err)
	}
	for k, v := range extra {
		if _, taken := m[k]; taken {
			return nil, fmt.Errorf("stages: run outcome key %q belongs to the observers", k)
		}
		m[k] = v
	}
	b, err = json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("stages: run outcome: %w", err)
	}
	return b, nil
}

// Scenario converts the manifest into the engine's scenario. Request IDs derive from the job, so
// a retried job uses the same ones. Exported so the trial replays exactly as the baseline did
// (Kiro RQ-1).
func (d *Deps) Scenario(m manifest.Manifest, l *queue.Lease) (replayengine.Scenario, error) {
	sc := replayengine.Scenario{
		ID: m.Scenario.ScenarioID, FailingStep: m.Scenario.FailingStep, Investigation: l.InvestigationID,
		ReplayEnv: map[string]string{"FROZEN_TIME": m.Determinism.FrozenTime, "RNG_SEED": strconv.FormatInt(m.Determinism.RNGSeed, 10)},
	}
	if sc.ID == "" {
		sc.ID = "baseline"
	}
	for _, step := range m.Scenario.Steps {
		path := step.Request.Path
		if len(step.Request.Query) > 0 {
			q := url.Values{}
			keys := make([]string, 0, len(step.Request.Query))
			for k := range step.Request.Query {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				q.Set(k, step.Request.Query[k])
			}
			path += "?" + q.Encode()
		}
		op := step.Request.Method + " " + step.Request.Path
		if step.StepID == m.Scenario.FailingStep || (m.Scenario.FailingStep == "" && len(sc.Steps) == len(m.Scenario.Steps)-1) {
			op = m.ExpectedFailure.StrictSignature.Operation
		}
		sc.Steps = append(sc.Steps, replayengine.Step{
			ID: step.StepID, Operation: op, Save: step.Save,
			Request: runnerapi.RequestSpec{
				Method: step.Request.Method, Path: path, Headers: step.Request.Headers, Body: step.Request.Body,
				TimeoutMS: 10000, WaitEventMS: 3000, RequestID: "req_" + l.JobID + "_" + step.StepID,
			},
		})
	}
	plan, err := d.MockPlan(m)
	if err != nil {
		return sc, err
	}
	sc.Mocks = plan
	return sc, nil
}

// MockPlan loads the manifest's recorded dependency fixtures and checks their digests. No
// fixtures means no plan: every dependency stays unreachable (fail closed). Exported for the
// trial (Kiro RQ-1).
func (d *Deps) MockPlan(m manifest.Manifest) (*mockrec.Plan, error) {
	if len(m.Dependencies) == 0 {
		return nil, nil
	}
	plan := &mockrec.Plan{}
	for _, dep := range m.Dependencies {
		b, err := os.ReadFile(filepath.Join(d.RepoRoot, filepath.FromSlash(dep.FixtureRef)))
		if err != nil {
			return nil, fmt.Errorf("mock fixture %s: %w", dep.FixtureRef, err)
		}
		if got := storage.Digest(b); got != dep.FixtureDigest {
			return nil, fmt.Errorf("mock fixture %s: digest %s does not match the manifest's %s", dep.FixtureRef, got, dep.FixtureDigest)
		}
		var md mockrec.Dependency
		if err := json.Unmarshal(b, &md); err != nil {
			return nil, fmt.Errorf("mock fixture %s: %w", dep.FixtureRef, err)
		}
		if md.Name != dep.Name {
			return nil, errors.New("mock fixture " + dep.FixtureRef + " is for " + md.Name + ", not " + dep.Name)
		}
		plan.Dependencies = append(plan.Dependencies, md)
	}
	return plan, nil
}
