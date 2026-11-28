package trial

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/runview"
	"timemachine/backend/internal/storage"
)

// runRow is one run the case runner returned, ready to store as a CANDIDATE sandbox run and its
// test execution (J03, spec task 5.5, design §28.8, §33.18).
type runRow struct {
	runID, execID       string
	suite, caseID       string
	repeat              int
	outcomeClass, state string
	durationMS          int64
	outcome, usage      []byte
	failures            []byte
	rule                *string // the contract rule the Judge held the run to; nil for a holdout (R8.5)
}

// runRows prepares the rows outside the completion transaction, so every encoding error is seen
// before anything is written. A holdout's failures keep only their kinds and its stored view has
// no row values: no stored text may describe a sealed input (R8.5).
func runRows(l *queue.Lease, runs []judge.Run, res judge.Result) ([]runRow, error) {
	if len(res.Runs) != len(runs) {
		return nil, fmt.Errorf("trial: the Judge read %d runs of %d", len(res.Runs), len(runs))
	}
	token := strconv.FormatInt(l.Token, 10)
	rows := make([]runRow, 0, len(runs))
	for i, run := range runs {
		rr := res.Runs[i]
		if rr.Suite != run.Suite || rr.CaseID != run.CaseID || rr.Repeat != run.Repeat {
			return nil, fmt.Errorf("trial: the Judge's run %d is %s/%s/%d, the runner's is %s/%s/%d",
				i, rr.Suite, rr.CaseID, rr.Repeat, run.Suite, run.CaseID, run.Repeat)
		}
		o := run.Outcome
		ev := runview.Of(o, run.Suite == judge.SuiteHoldout)
		outcome, err := json.Marshal(struct {
			runview.Evidence
			Incomplete bool   `json:"incomplete"`
			Image      string `json:"image"`
			WarmClone  bool   `json:"warm_clone"`
		}{ev, o.Incomplete != "", o.Image.Tag, o.WarmClone})
		if err != nil {
			return nil, fmt.Errorf("trial: run outcome: %w", err)
		}
		usage, err := json.Marshal(o.Host)
		if err != nil {
			return nil, fmt.Errorf("trial: run host report: %w", err)
		}
		fails := make([]map[string]string, 0, len(rr.Failures))
		for _, f := range rr.Failures {
			entry := map[string]string{"kind": f.Kind}
			if run.Suite != judge.SuiteHoldout {
				entry["detail"] = f.Detail
			}
			fails = append(fails, entry)
		}
		failures, err := json.Marshal(fails)
		if err != nil {
			return nil, fmt.Errorf("trial: run failures: %w", err)
		}
		repeat := strconv.Itoa(run.Repeat)
		runID := storage.StableID("run", l.JobID, token, string(run.Suite), run.CaseID, repeat)
		var rule *string
		if run.Suite != judge.SuiteHoldout && rr.Rule != "" {
			rule = &rr.Rule
		}
		rows = append(rows, runRow{
			runID: runID, execID: storage.StableID("tex", runID),
			suite: string(run.Suite), caseID: run.CaseID, repeat: run.Repeat,
			outcomeClass: rr.OutcomeClass, state: string(rr.State), durationMS: o.Duration.Milliseconds(),
			outcome: outcome, usage: usage, failures: failures, rule: rule,
		})
	}
	return rows, nil
}

// storeRuns writes the prepared rows in the caller's transaction, with the lease's worker,
// generation and fencing token, so cleanup and audit name each run exactly (§33.9).
func storeRuns(ctx context.Context, tx pgx.Tx, l *queue.Lease, manifestID, patchID, commit string, rows []runRow) error {
	for _, r := range rows {
		if _, err := tx.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, patch_id, generation, run_type, status, worker_id, fencing_token,
			commit_sha, outcome, resource_usage, started_at, completed_at)
			VALUES ($1, $2, $3, $4, 'CANDIDATE', 'COMPLETED', $5, $6, $7, $8, $9, now() - make_interval(secs => $10::double precision / 1000), now())`,
			r.runID, manifestID, patchID, int(l.Token), l.WorkerID, l.Token, commit, r.outcome, r.usage, r.durationMS); err != nil {
			return fmt.Errorf("trial: store run %s/%s/%d: %w", r.suite, r.caseID, r.repeat, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures, contract_rule)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			r.execID, r.runID, r.suite, r.caseID, r.repeat, r.outcomeClass, r.state, r.failures, r.rule); err != nil {
			return fmt.Errorf("trial: store execution %s/%s/%d: %w", r.suite, r.caseID, r.repeat, err)
		}
	}
	return nil
}
