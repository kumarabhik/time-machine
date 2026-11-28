package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/worker"
)

// replayCase is the original failing scenario as a case, so the Judge holds the patched code to
// the contract on the very request that failed in production. It names no contract rule: nobody
// wrote it, and the Judge uses the rule the contract selects for it.
func replayCase(m manifest.Manifest) judge.Case {
	c := judge.Case{Suite: judge.SuiteReplay, CaseID: "R0", Intent: "the original failing scenario", Expect: judge.Expect{NoPanic: true}}
	for _, s := range m.Scenario.Steps {
		path := s.Request.Path
		if len(s.Request.Query) > 0 {
			keys := make([]string, 0, len(s.Request.Query))
			for k := range s.Request.Query {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			q := url.Values{}
			for _, k := range keys {
				q.Set(k, s.Request.Query[k])
			}
			path += "?" + q.Encode()
		}
		c.Steps = append(c.Steps, judge.CaseStep{
			Request: judge.CaseRequest{Method: s.Request.Method, Path: path, Headers: s.Request.Headers, Body: s.Request.Body},
			Save:    s.Save,
		})
	}
	return c
}

// verify runs the third stage of an attempt: it re-applies the stored patch, refuses to run
// anything unless the tree is the stored one, has the case runner execute every case, and has the
// Judge, never an agent, issue the verdict (R1, R5, R6).
func (d *Deps) verify(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	start := d.cfg.Clock() // the stage's measured duration feeds the next attempt's estimate (§35.2 rule 5, DEC-056)
	e, err := d.loadEnv(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if e.inv.Status != investigation.Validating {
		return worker.Result{}, wrongState(StageVerify, e.inv.Status, investigation.Validating)
	}
	if err := d.loadRest(ctx, e); err != nil {
		return worker.Result{}, err
	}
	if d.pastDeadline(e) {
		return d.budgetStop(e, "investigation_deadline", "the investigation's time cap ran out before the verify stage"), nil
	}
	if d.cfg.Runner == nil {
		return worker.Result{}, worker.Permanent(errors.New("trial: no case runner is configured (J03), so no case can be executed"))
	}

	var patchID, treeHash, patchHash string
	var rawEdits, rawWarnings []byte
	var attempt int
	err = d.cfg.Pool.QueryRow(ctx, `SELECT id, attempt_number, COALESCE(tree_hash, ''), COALESCE(patch_hash, ''), edits, literal_warnings
		FROM patches WHERE investigation_id = $1 AND status = 'APPLIED' ORDER BY attempt_number DESC LIMIT 1`, e.id).
		Scan(&patchID, &attempt, &treeHash, &patchHash, &rawEdits, &rawWarnings)
	if err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the verify stage needs an applied patch: %w", err))
	}
	var warnings []string
	if err := json.Unmarshal(rawWarnings, &warnings); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: stored patch %s literal_warnings: %w", patchID, err))
	}
	frozen, ok, err := LoadFrozen(ctx, d.cfg.Pool, e.id)
	if err != nil {
		return worker.Result{}, err
	}
	if !ok {
		return worker.Result{}, worker.Permanent(errors.New("trial: the verify stage needs a frozen case set"))
	}

	// re-apply: nothing runs unless the tree is exactly the stored one
	var edits []patch.Edit
	if err := json.Unmarshal(rawEdits, &edits); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: stored edits: %w", err))
	}
	files, err := d.cfg.Files(ctx, e.repoDir(d.cfg.RepoRoot), e.m.Source.CommitSHA)
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: base commit: %w", err)
	}
	applied, err := patch.Apply(ctx, e.m.Source.CommitSHA, e.policy(), files, edits, capturedBody(e.m))
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: re-apply the patch: %w", err)
	}
	if len(applied.Violations) > 0 || applied.TreeHash != treeHash || applied.PatchHash != patchHash {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the re-applied patch is not the stored one (tree %q, stored %q); nothing is executed", applied.TreeHash, treeHash))
	}

	in := d.loadInputs(e)
	var validated Validated
	if in.pins.Contract {
		if validated, err = frozen.Validated(in.contract); err != nil {
			return worker.Result{}, worker.Permanent(err)
		}
	}
	cases := []judge.Case{replayCase(e.m)}
	cases = append(cases, in.protected.Cases()...)
	cases = append(cases, validated.Accepted()...)
	cases = append(cases, in.holdout.Cases()...)

	var runs []judge.Run
	var buildError string
	mode := "mode not reported by the case runner"
	if in.pins.Contract && in.pins.Fixture {
		runCtx := ctx
		if e.inv.StartedAt != nil {
			var cancel context.CancelFunc
			runCtx, cancel = context.WithDeadline(ctx, e.inv.StartedAt.Add(d.cfg.Caps.Investigation))
			defer cancel()
		}
		req := RunRequest{Lease: l, Reg: e.reg, Manifest: e.m, Commit: e.m.Source.CommitSHA, Overlay: applied.Overlay, Cases: cases}
		if rr, ok := d.cfg.Runner.(ReportingRunner); ok {
			var rep RunReport
			runs, rep, err = rr.RunReported(runCtx, req)
			mode = fmt.Sprintf("mode %s: %s", rep.Mode, rep.Reason)
		} else {
			runs, err = d.cfg.Runner.Run(runCtx, req)
		}
		var be *sandbox.BuildError
		switch {
		case errors.As(err, &be):
			// the candidate does not compile: the patch's fault, judged GUILTY with nothing run (A-5)
			buildError, runs = be.Output, nil
		case errors.Is(err, sandbox.ErrAdmission):
			return d.budgetStop(e, "sandbox_admission", err.Error()), nil
		case errors.Is(err, context.DeadlineExceeded) && d.pastDeadline(e):
			return d.budgetStop(e, "investigation_deadline", "the time cap ran out while the cases were running"), nil
		case err != nil:
			return worker.Result{}, err // infrastructure: retried, never a verdict (R4.7)
		}
	}

	res := judge.Evaluate(d.judgeInput(e, in, attemptFacts{
		attempt: attempt, patchID: patchID, cases: cases, adequacy: validated.Adequacy, runs: runs, testSetHash: frozen.Hash, retried: l.Attempts > 1,
		patch: judge.PatchFacts{LiteralWarnings: warnings, TreeHash: treeHash, PatchHash: patchHash, BuildError: buildError},
	}))
	rows, err := runRows(l, runs, res)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	verifyMS := d.cfg.Clock().Sub(start).Milliseconds()
	var repeats *judge.RepeatPolicy
	if len(runs) > 0 {
		var seed *uint64
		if s, ok := d.cfg.Runner.(SeedReporter); ok {
			v := s.ShuffleSeed(e.id)
			seed = &v
		}
		p := judge.RepeatPolicyOf(seed)
		repeats = &p
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if err := guard(ctx, tx, e.id, e.inv.Status, e.inv.Version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE patches SET status = 'VERIFIED' WHERE id = $1`, patchID); err != nil {
			return fmt.Errorf("trial: update the patch: %w", err)
		}
		if err := storeRuns(ctx, tx, l, e.manifestID, patchID, e.m.Source.CommitSHA, rows); err != nil {
			return err
		}
		if len(runs) > 0 {
			if _, err := ledger.Append(ctx, tx, e.id, ledger.Entry{Source: fmt.Sprintf("case_runner attempt %d", attempt),
				Expected: "a fresh database for every case and repeat", Observed: mode, Result: ledger.Info}); err != nil {
				return err
			}
		}
		if err := d.caseEvents(ctx, tx, e.id, attempt, res); err != nil {
			return err
		}
		if err := d.writeVerdict(ctx, tx, e, res, repeats, map[string]any{"verify_ms": verifyMS}); err != nil {
			return err
		}
		return d.afterVerdict(ctx, tx, e, investigation.Validating, e.inv.Version, attempt, res.Verdict.Verdict)
	}}, nil
}

// caseEvents writes one case_result event per visible case and a single count-only event for the
// sealed holdouts (R8.5).
func (d *Deps) caseEvents(ctx context.Context, tx pgx.Tx, id string, attempt int, res judge.Result) error {
	var total, passed, failed int
	for _, c := range res.Cases {
		if c.Suite == judge.SuiteHoldout {
			total++
			switch c.State {
			case judge.Pass:
				passed++
			case judge.Fail:
				failed++
			}
			continue
		}
		failures := make([]map[string]string, 0, len(c.Failures))
		for _, f := range c.Failures {
			failures = append(failures, map[string]string{"kind": f.Kind, "detail": f.Detail})
		}
		if _, err := investigation.AppendEvent(ctx, tx, id, "case_result", map[string]any{
			"attempt": attempt, "suite": string(c.Suite), "case_id": c.CaseID, "state": string(c.State), "outcome_class": c.OutcomeClass,
			"repeats": c.Repeats, "nondeterministic": c.Nondeterministic, "failures": failures,
		}, "FRESH"); err != nil {
			return err
		}
	}
	if total == 0 {
		return nil
	}
	_, err := investigation.AppendEvent(ctx, tx, id, "case_result", map[string]any{
		"attempt": attempt, "suite": string(judge.SuiteHoldout), "total": total, "passed": passed, "failed": failed,
	}, "FRESH")
	return err
}
