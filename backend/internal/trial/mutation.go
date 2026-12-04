package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/mutation"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// DefaultMutationBudget bounds one mutation run's wall-clock time (about 90 s per mutant measured
// for an attempt, six mutants and the baseline). Mutants that did not start in time are NOT_RUN.
const DefaultMutationBudget = 15 * time.Minute

const maxFailedCases = 10

// MutationHandler is the job handler of queue.JobMutation (P2-09, design A28.4). It re-applies the
// stored PROVEN patch, runs the visible cases once on the unmutated code (the baseline) and once on
// each mutant, and stores a report of which suite failed which mutant. It is a report about the
// tests: it never writes a verdict, never moves the investigation, never runs a sealed holdout.
func (d *Deps) MutationHandler() worker.Handler { return d.mutationRun }

func (d *Deps) mutationRun(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	runID, ok := mutation.Payload(l.Payload)
	if !ok {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: bad mutation job payload %s", l.Payload))
	}
	var status, patchID, verdictID string
	var maxMutants int
	err := d.cfg.Pool.QueryRow(ctx, `SELECT status, patch_id, verdict_id, max_mutants FROM mutation_runs WHERE id = $1 AND investigation_id = $2`,
		runID, l.InvestigationID).Scan(&status, &patchID, &verdictID, &maxMutants)
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: mutation run %s of %s not found", runID, l.InvestigationID))
	}
	if err != nil {
		return worker.Result{}, err
	}
	if status != mutation.StatusRunning {
		return worker.Result{}, nil // a duplicate or stale job
	}
	if d.cfg.Runner == nil {
		return worker.Result{}, worker.Permanent(errors.New("trial: no case runner is configured, so no mutant can be run"))
	}
	e, err := d.loadEnv(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if e.inv.Status == investigation.Cancelling || e.inv.Status == investigation.Cancelled {
		return worker.Result{}, worker.Permanent(errors.New("trial: the investigation was cancelled"))
	}
	if err := d.loadRest(ctx, e); err != nil {
		return worker.Result{}, err
	}

	// the run names one PROVEN attempt and its patch; nothing else is mutated
	var verdict string
	var attempt int
	if err := d.cfg.Pool.QueryRow(ctx, `SELECT verdict, attempt_number FROM verdicts WHERE id = $1 AND investigation_id = $2`,
		verdictID, e.id).Scan(&verdict, &attempt); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the run's verdict: %w", err))
	}
	if verdict != "PROVEN" {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the run's verdict is %s, not PROVEN", verdict))
	}
	var treeHash, patchHash string
	var rawEdits, rawWarnings []byte
	if err := d.cfg.Pool.QueryRow(ctx, `SELECT COALESCE(tree_hash, ''), COALESCE(patch_hash, ''), edits, literal_warnings
		FROM patches WHERE id = $1 AND investigation_id = $2 AND attempt_number = $3 AND status IN ('APPLIED', 'VERIFIED')`,
		patchID, e.id, attempt).Scan(&treeHash, &patchHash, &rawEdits, &rawWarnings); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the run's patch: %w", err))
	}
	var warnings []string
	if err := json.Unmarshal(rawWarnings, &warnings); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: stored patch %s literal_warnings: %w", patchID, err))
	}
	frozen, found, err := LoadFrozen(ctx, d.cfg.Pool, e.id)
	if err != nil {
		return worker.Result{}, err
	}
	if !found {
		return worker.Result{}, worker.Permanent(errors.New("trial: the run needs a frozen case set"))
	}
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
	if !in.pins.Contract || !in.pins.Fixture {
		return worker.Result{}, worker.Permanent(errors.New("trial: the contract or the fixture is not the pinned one; nothing is executed"))
	}
	validated, err := frozen.Validated(in.contract)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	// the visible cases only: the sealed holdouts are never executed for a report
	cases := []judge.Case{replayCase(e.m)}
	cases = append(cases, in.protected.Cases()...)
	cases = append(cases, validated.Accepted()...)

	// the files a mutant may live in: the ones the Defense may edit, as patched
	contents := map[string][]byte{}
	for _, p := range patch.EditableFiles(files, e.policy()) {
		if path.Ext(p) != ".go" {
			continue
		}
		if b, ok := applied.Overlay[p]; ok {
			contents[p] = b
			continue
		}
		b, err := files.Read(ctx, p)
		if err != nil {
			return worker.Result{}, fmt.Errorf("trial: read %s: %w", p, err)
		}
		contents[p] = b
	}
	changed := map[string]bool{}
	for p := range applied.Overlay {
		changed[p] = true
	}
	mutants := mutation.Generate(contents, changed, maxMutants)

	budget := d.cfg.Caps.Mutation
	if budget <= 0 {
		budget = DefaultMutationBudget
	}
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	// runVisible runs every visible case on an overlay and returns the Judge's per-case states.
	// The Judge's verdict in the result is ignored: only each case's own state is read.
	runVisible := func(overlay map[string][]byte) ([]judge.CaseResult, error) {
		req := RunRequest{Lease: l, Reg: e.reg, Manifest: e.m, Commit: e.m.Source.CommitSHA, Overlay: overlay, Cases: cases}
		runs, err := d.cfg.Runner.Run(runCtx, req)
		if err != nil {
			return nil, err
		}
		res := judge.Evaluate(d.judgeInput(e, in, attemptFacts{
			attempt: attempt, patchID: patchID, cases: cases, adequacy: validated.Adequacy, runs: runs, testSetHash: frozen.Hash,
			patch: judge.PatchFacts{LiteralWarnings: warnings, TreeHash: treeHash, PatchHash: patchHash},
		}))
		return res.Cases, nil
	}

	out := mutation.Result{Baseline: mutation.BaselinePassed, Mutants: make([]mutation.MutantResult, 0, len(mutants))}
	notRun := func(m mutation.Mutant, why string) mutation.MutantResult {
		return mutation.MutantResult{ID: m.ID, Path: m.Path, Line: m.Line, Operator: m.Operator, Original: m.Original, Replacement: m.Replacement,
			Outcome: mutation.OutcomeNotRun, KilledBy: []string{}, FailedCases: []string{}, Detail: why}
	}

	// the baseline: the proven patch itself must pass every visible case, or no kill means anything
	cs, err := runVisible(applied.Overlay)
	var be *sandbox.BuildError
	switch {
	case errors.As(err, &be):
		out.Baseline, out.BaselineDetail = mutation.BaselineFailed, "the proven patch does not build: "+trimTo(be.Output, 200)
	case errors.Is(err, sandbox.ErrAdmission):
		// nothing was measured yet: retried by the queue, and a run whose job spends its attempts shows FAILED
		return worker.Result{}, err
	case err != nil:
		return worker.Result{}, err
	default:
		if bad := nonPassing(cs); len(bad) > 0 {
			out.Baseline, out.BaselineDetail = mutation.BaselineFailed, "the proven patch did not pass visible cases: "+strings.Join(bad, ", ")
		}
	}
	if out.Baseline == mutation.BaselineFailed {
		for _, m := range mutants {
			out.Mutants = append(out.Mutants, notRun(m, "the baseline failed"))
		}
	}

	stopped := ""
	for i := 0; i < len(mutants) && out.Baseline == mutation.BaselinePassed; i++ {
		m := mutants[i]
		if stopped != "" || runCtx.Err() != nil {
			if stopped == "" {
				stopped = "the time budget of the run ran out"
			}
			out.Mutants = append(out.Mutants, notRun(m, stopped))
			continue
		}
		overlay := make(map[string][]byte, len(applied.Overlay)+1)
		for k, v := range applied.Overlay {
			overlay[k] = v
		}
		overlay[m.Path] = m.Content
		cs, err := runVisible(overlay)
		switch {
		case errors.As(err, &be):
			r := notRun(m, "the mutant does not build: "+trimTo(be.Output, 200))
			r.Outcome = mutation.OutcomeBuildError
			out.Mutants = append(out.Mutants, r)
		case errors.Is(err, sandbox.ErrAdmission):
			stopped = "the sandbox admission limit stopped the run: " + err.Error()
			out.Mutants = append(out.Mutants, notRun(m, stopped))
		case errors.Is(err, context.DeadlineExceeded) && runCtx.Err() != nil && ctx.Err() == nil:
			stopped = "the time budget of the run ran out"
			out.Mutants = append(out.Mutants, notRun(m, stopped))
		case err != nil:
			return worker.Result{}, err // infrastructure: retried, never a result
		default:
			out.Mutants = append(out.Mutants, classify(m, cs))
		}
	}
	out.Summary = mutation.Summarize(out.Baseline == mutation.BaselinePassed, out.Mutants)

	raw, err := json.Marshal(out)
	if err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: mutation result: %w", err))
	}
	digest := storage.Digest(raw)
	observed := out.Summary.Statement
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE mutation_runs SET status = 'COMPLETED', result = $2, completed_at = now() WHERE id = $1 AND status = 'RUNNING'`, runID, raw)
		if err != nil {
			return fmt.Errorf("trial: complete the mutation run: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return nil // another job finished the run first
		}
		// one INFO entry; the investigation's state, version and verdicts are not touched
		if _, err := ledger.Append(ctx, tx, e.id, ledger.Entry{Source: "mutation_test",
			Expected: "visible cases fail on known faults in the proven patch", Observed: observed, Digest: digest, Result: ledger.Info}); err != nil {
			return err
		}
		return nil
	}}, nil
}

// classify turns one mutant's case results into its outcome. Only a FAIL kills; ERROR, MISSING and a
// nondeterministic failure are inconclusive, never a kill and never a survivor.
func classify(m mutation.Mutant, cases []judge.CaseResult) mutation.MutantResult {
	r := mutation.MutantResult{ID: m.ID, Path: m.Path, Line: m.Line, Operator: m.Operator, Original: m.Original, Replacement: m.Replacement,
		KilledBy: []string{}, FailedCases: []string{}}
	var unclear []string
	for _, c := range cases {
		if c.Suite == judge.SuiteHoldout {
			continue
		}
		switch {
		case c.State == judge.Pass:
		case c.State == judge.Fail && !c.Nondeterministic:
			if s := string(c.Suite); !slices.Contains(r.KilledBy, s) {
				r.KilledBy = append(r.KilledBy, s)
			}
			if len(r.FailedCases) < maxFailedCases {
				r.FailedCases = append(r.FailedCases, c.CaseID)
			}
		default:
			unclear = append(unclear, c.CaseID)
		}
	}
	slices.Sort(r.KilledBy)
	switch {
	case len(r.KilledBy) > 0:
		r.Outcome = mutation.OutcomeKilled
	case len(unclear) > 0:
		r.Outcome = mutation.OutcomeInconclusive
		r.Detail = "no case failed cleanly; not conclusive: " + strings.Join(firstN(unclear, maxFailedCases), ", ")
	default:
		r.Outcome = mutation.OutcomeSurvived
	}
	return r
}

func nonPassing(cases []judge.CaseResult) []string {
	var out []string
	for _, c := range cases {
		if c.Suite != judge.SuiteHoldout && c.State != judge.Pass {
			out = append(out, c.CaseID)
		}
	}
	return firstN(out, maxFailedCases)
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func trimTo(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
