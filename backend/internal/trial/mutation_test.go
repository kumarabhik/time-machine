package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/mutation"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
)

// richFix is a proven patch with three mutation candidates: the if condition (negation and `<` to
// `<=`) and the `+` (to `-`). Nothing in it is a marker the fake runner reacts to.
const richFix = "if n < 0 {\n\t\treturn 0\n\t}\n\treturn n + 1"

// mutRunner stands in for the case runner when mutants run. The mutated source decides what each
// mutant does, the way a real mutant would change the service's behavior:
//
//	`!(n < 0)`  fails every case (a defect every suite sees)
//	`n <= 0`    fails only the Prosecutor's cases
//	`n - 1`     fails nothing (an equivalent mutant: it survives)
//
// Hooks let a test fail one call.
type mutRunner struct {
	fake *fakeRunner
	mu   sync.Mutex
	Seen []string
	Hook func(call int, src string) error
}

func (r *mutRunner) Run(ctx context.Context, req RunRequest) ([]judge.Run, error) {
	src := string(req.Overlay["svc/handler.go"])
	r.mu.Lock()
	r.Seen = append(r.Seen, src)
	call := len(r.Seen)
	r.mu.Unlock()
	if r.Hook != nil {
		if err := r.Hook(call, src); err != nil {
			return nil, err
		}
	}
	marker := ""
	switch {
	case strings.Contains(src, "!(n < 0)"):
		marker = "// BUGGY_ALL"
	case strings.Contains(src, "n <= 0"):
		marker = "// BUGGY_ADV"
	}
	overlay := map[string][]byte{}
	for k, v := range req.Overlay {
		overlay[k] = v
	}
	overlay["svc/handler.go"] = []byte(src + "\n" + marker)
	req.Overlay = overlay
	return r.fake.Run(ctx, req)
}

// mutationFixture is a fixture whose attempt 1 is PROVEN, with a mutation run asked for.
func mutationFixture(t *testing.T, max int) (*fixture, *mutRunner, mutation.Run) {
	t.Helper()
	return mutationFixtureWith(t, max, nil, func(int) []patch.Edit {
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: richFix}}
	})
}

// mutationFixtureWith adds files to the base commit and sets the Defense's edits.
func mutationFixtureWith(t *testing.T, max int, extra map[string]string, edits func(int) []patch.Edit) (*fixture, *mutRunner, mutation.Run) {
	t.Helper()
	fx := newFixture(t)
	for p, c := range extra {
		fx.files[p] = patch.MemFile{Content: []byte(c)}
	}
	fx.agents.Edits = edits
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "PROVEN" {
		t.Fatalf("verdict = %q", got)
	}
	mr := &mutRunner{fake: fx.runner}
	fx.deps.cfg.Runner = mr
	project := fx.scalar(`SELECT inc.project_id FROM investigations i JOIN incidents inc ON inc.id = i.incident_id WHERE i.id = 'inv_1'`)
	run, err := (&mutation.Service{Pool: fx.pool}).Start(context.Background(), project, "inv_1", "usr_1", max)
	if err != nil {
		t.Fatal(err)
	}
	return fx, mr, run
}

// runMutation runs the handler for the run's job and commits its writes, as the worker does.
func (fx *fixture) runMutation(run mutation.Run) (handlerErr, commitErr error) {
	fx.t.Helper()
	l := fx.lease("")
	l.Type, l.Payload = queue.JobMutation, json.RawMessage(fmt.Sprintf(`{"run_id":%q}`, run.ID))
	res, err := fx.deps.MutationHandler()(context.Background(), l)
	if err != nil {
		return err, nil
	}
	if res.Write == nil {
		return nil, nil
	}
	return nil, pgx.BeginFunc(context.Background(), fx.pool, func(tx pgx.Tx) error { return res.Write(context.Background(), tx) })
}

func (fx *fixture) mustRunMutation(run mutation.Run) mutation.Result {
	fx.t.Helper()
	if h, c := fx.runMutation(run); h != nil || c != nil {
		fx.t.Fatalf("mutation run: handler error %v, commit error %v", h, c)
	}
	var raw string
	if err := fx.pool.QueryRow(context.Background(), `SELECT result::text FROM mutation_runs WHERE id = $1 AND status = 'COMPLETED'`, run.ID).Scan(&raw); err != nil {
		fx.t.Fatalf("the run is not completed: %v", err)
	}
	var res mutation.Result
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		fx.t.Fatal(err)
	}
	return res
}

func byID(res mutation.Result) map[string]mutation.MutantResult {
	m := map[string]mutation.MutantResult{}
	for _, r := range res.Mutants {
		m[r.ID] = r
	}
	return m
}

func TestMutation_KillsSurvivorsAndWhoKilledWhat(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	verdictDoc := fx.scalar(`SELECT document::text FROM verdicts WHERE attempt_number = 1`)
	before := fx.scalar(`SELECT status || version || candidate_verdict FROM investigations WHERE id = 'inv_1'`)

	res := fx.mustRunMutation(run)
	if res.Baseline != mutation.BaselinePassed || len(res.Mutants) != 3 {
		t.Fatalf("baseline %s, %d mutants: %+v", res.Baseline, len(res.Mutants), res.Mutants)
	}
	m := byID(res)
	// M1 negates the if, M2 turns `<` into `<=`, M3 turns `+` into `-` (source order)
	if m["M1"].Operator != mutation.NegateCondition || m["M1"].Outcome != mutation.OutcomeKilled ||
		!hasString(m["M1"].KilledBy, "replay") || !hasString(m["M1"].KilledBy, "protected") || !hasString(m["M1"].KilledBy, "adversarial") {
		t.Errorf("M1 = %+v", m["M1"])
	}
	if m["M2"].Outcome != mutation.OutcomeKilled || len(m["M2"].KilledBy) != 1 || m["M2"].KilledBy[0] != "adversarial" || len(m["M2"].FailedCases) == 0 {
		t.Errorf("M2 = %+v: only the Prosecutor's cases fail it", m["M2"])
	}
	if m["M3"].Outcome != mutation.OutcomeSurvived || len(m["M3"].KilledBy) != 0 {
		t.Errorf("M3 = %+v", m["M3"])
	}
	s := res.Summary
	if s.Evaluated != 3 || s.Killed != 2 || s.Survived != 1 || s.KilledOnlyByProsecutor != 1 || s.KilledWithoutProsecutor != 1 || s.KilledByProsecutor != 2 || s.Rate == nil {
		t.Errorf("summary %+v", s)
	}

	// one baseline run plus one per mutant; the sealed holdouts never run
	if len(mr.Seen) != 4 || len(fx.runner.Reqs) != 1+1+3 { // verify's own call, the baseline, three mutants
		t.Fatalf("%d runner calls (%d recorded by the fake)", len(mr.Seen), len(fx.runner.Reqs))
	}
	for _, req := range fx.runner.Reqs[1:] {
		for _, c := range req.Cases {
			if c.Suite == judge.SuiteHoldout {
				t.Fatalf("a mutation run executed the sealed holdout case %s", c.CaseID)
			}
		}
		if len(req.Overlay) != 1 || req.Commit != baseCommit {
			t.Errorf("overlay %v, commit %q", len(req.Overlay), req.Commit)
		}
	}

	// the report changes nothing about the investigation or its verdict
	if after := fx.scalar(`SELECT status || version || candidate_verdict FROM investigations WHERE id = 'inv_1'`); after != before {
		t.Errorf("investigation %q became %q", before, after)
	}
	if fx.scalar(`SELECT count(*) FROM verdicts`) != "1" || fx.scalar(`SELECT document::text FROM verdicts WHERE attempt_number = 1`) != verdictDoc {
		t.Error("a verdict changed or was added")
	}
	if fx.scalar(`SELECT count(*) FROM evidence_ledger WHERE source = 'mutation_test' AND result = 'INFO'`) != "1" {
		t.Error("expected one INFO ledger entry")
	}
	if v, err := ledger.Verify(context.Background(), fx.pool, nil, fx.scalar(`SELECT project_id FROM incidents LIMIT 1`), "inv_1"); err != nil || v.Status != ledger.StatusValid {
		t.Errorf("the ledger no longer verifies: %+v, %v", v, err)
	}
}

func TestMutation_MaxMutantsIsRespected(t *testing.T) {
	fx, mr, run := mutationFixture(t, 2)
	res := fx.mustRunMutation(run)
	if len(res.Mutants) != 2 || len(mr.Seen) != 3 {
		t.Fatalf("%d mutants, %d runs", len(res.Mutants), len(mr.Seen))
	}
}

func TestMutation_AFailingBaselineMakesNothingMeaningful(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	// the unmutated patched code fails a visible case: its overlay now carries a defect marker
	mr.fake.Tweak = func(c judge.Case, _ int, o *replayengine.ScenarioOutcome) {
		if c.Suite == judge.SuiteProtected {
			o.Steps[0].Observation.Status = 500
		}
	}
	res := fx.mustRunMutation(run)
	if res.Baseline != mutation.BaselineFailed || res.BaselineDetail == "" || len(mr.Seen) != 1 {
		t.Fatalf("baseline %s (%q), %d runs", res.Baseline, res.BaselineDetail, len(mr.Seen))
	}
	for _, m := range res.Mutants {
		if m.Outcome != mutation.OutcomeNotRun {
			t.Errorf("%s ran although the baseline failed: %+v", m.ID, m)
		}
	}
	if res.Summary.Rate != nil || res.Summary.Killed != 0 || !strings.Contains(res.Summary.Statement, "itself failed") {
		t.Errorf("summary %+v", res.Summary)
	}
}

func TestMutation_AMutantThatDoesNotCompileSaysNothingAboutTheTests(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	mr.Hook = func(_ int, src string) error {
		if strings.Contains(src, "n - 1") {
			return fmt.Errorf("caserun: %w", &sandbox.BuildError{Output: "svc/handler.go:5: invalid operation"})
		}
		return nil
	}
	res := fx.mustRunMutation(run)
	m := byID(res)["M3"]
	if m.Outcome != mutation.OutcomeBuildError || m.Detail == "" {
		t.Fatalf("M3 = %+v", m)
	}
	if res.Summary.Evaluated != 2 || res.Summary.BuildErrors != 1 || res.Summary.Survived != 0 {
		t.Errorf("summary %+v: a build error is neither killed nor survived", res.Summary)
	}
}

func TestMutation_AnAdmissionStopLeavesTheRestNotRunAndKeepsWhatRan(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	mr.Hook = func(call int, _ string) error {
		if call == 3 { // baseline, M1, then M2 is refused
			return fmt.Errorf("caserun: %w", sandbox.ErrAdmission)
		}
		return nil
	}
	res := fx.mustRunMutation(run)
	m := byID(res)
	if m["M1"].Outcome != mutation.OutcomeKilled || m["M2"].Outcome != mutation.OutcomeNotRun || m["M3"].Outcome != mutation.OutcomeNotRun || m["M2"].Detail == "" {
		t.Fatalf("results %+v", res.Mutants)
	}
	if res.Summary.NotRun != 2 || res.Summary.Evaluated != 1 {
		t.Errorf("summary %+v", res.Summary)
	}
}

func TestMutation_AnInfrastructureErrorIsRetriedAndWritesNothing(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	mr.Hook = func(call int, _ string) error {
		if call == 2 {
			return errors.New("docker: daemon gone")
		}
		return nil
	}
	h, c := fx.runMutation(run)
	if h == nil || c != nil || isPermanent(h) {
		t.Fatalf("handler error %v (permanent %v), commit error %v: infrastructure is retried, never a result", h, isPermanent(h), c)
	}
	if fx.scalar(`SELECT status FROM mutation_runs`) != "RUNNING" || fx.scalar(`SELECT count(*) FROM evidence_ledger WHERE source = 'mutation_test'`) != "0" {
		t.Error("an unfinished run wrote a result")
	}
}

func TestMutation_AStaleOrBadJobDoesNothingOrFailsPermanently(t *testing.T) {
	fx, _, run := mutationFixture(t, 0)
	fx.mustRunMutation(run)
	calls := len(fx.runner.Reqs)
	if h, c := fx.runMutation(run); h != nil || c != nil || len(fx.runner.Reqs) != calls {
		t.Errorf("a finished run was run again: %v %v, %d calls", h, c, len(fx.runner.Reqs)-calls)
	}
	l := fx.lease("")
	for name, payload := range map[string]string{"no run id": `{}`, "unknown run": `{"run_id":"mut_nope"}`, "not json": `x`} {
		l.Payload = json.RawMessage(payload)
		if _, err := fx.deps.MutationHandler()(context.Background(), l); err == nil || !isPermanent(err) {
			t.Errorf("%s: error %v, want a permanent failure", name, err)
		}
	}
}

func TestMutation_ATamperedPatchIsNeverMutated(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE patches SET tree_hash = 'sha256:`+strings.Repeat("0", 64)+`' WHERE attempt_number = 1`); err != nil {
		t.Fatal(err)
	}
	h, _ := fx.runMutation(run)
	if h == nil || !isPermanent(h) || len(mr.Seen) != 0 {
		t.Fatalf("error %v, %d runs: nothing runs when the re-applied tree differs from the stored one", h, len(mr.Seen))
	}
}

func TestMutation_NoCaseRunnerIsAPermanentFailure(t *testing.T) {
	fx, _, run := mutationFixture(t, 0)
	fx.deps.cfg.Runner = nil
	if h, _ := fx.runMutation(run); h == nil || !isPermanent(h) {
		t.Fatalf("error %v", h)
	}
}

func hasString(list []string, s string) bool { return slices.Contains(list, s) }

func TestMutation_EachMutantStandsAloneOnTheProvenPatch(t *testing.T) {
	other := "package svc\n\nfunc Other(n int) int {\n\treturn n * 2\n}\n"
	fx, _, run := mutationFixtureWith(t, 0, map[string]string{"svc/other.go": other}, func(int) []patch.Edit {
		return []patch.Edit{
			{Path: "svc/handler.go", Search: "return n", Replace: richFix},
			{Path: "svc/other.go", Search: "return n * 2", Replace: "return n*2 + 1"},
		}
	})
	res := fx.mustRunMutation(run)
	if len(res.Mutants) != 4 || res.Mutants[3].Path != "svc/other.go" {
		t.Fatalf("mutants %+v", res.Mutants)
	}
	reqs := fx.runner.Reqs[1:] // after the verify stage's own call
	base := reqs[0].Overlay
	for i, req := range reqs[1:] {
		m := res.Mutants[i]
		for p, content := range base {
			if p != m.Path && string(req.Overlay[p]) != string(content) {
				t.Errorf("mutant %s (in %s) ran with %s changed: mutants must not stack", m.ID, m.Path, p)
			}
		}
		if string(req.Overlay[m.Path]) == string(base[m.Path]) {
			t.Errorf("mutant %s ran the unmutated %s", m.ID, m.Path)
		}
	}
}

func TestMutation_AnErrorOrNondeterministicCaseIsInconclusiveNeverAKill(t *testing.T) {
	fx, mr, run := mutationFixture(t, 0)
	// only the `n - 1` mutant answers differently on repeat 2 of one case: the case disagrees with
	// itself, which is reported, never counted as a kill and never as a survivor
	mr.fake.Tweak = func(c judge.Case, repeat int, o *replayengine.ScenarioOutcome) {
		if strings.Contains(mr.current(), "n - 1") && c.CaseID == "P1" && repeat == 2 {
			o.Steps[0].Observation.Status = 500
		}
	}
	res := fx.mustRunMutation(run)
	m := byID(res)["M3"]
	if m.Outcome != mutation.OutcomeInconclusive || len(m.KilledBy) != 0 || m.Detail == "" {
		t.Fatalf("M3 = %+v", m)
	}
	if res.Summary.Evaluated != 2 || res.Summary.Inconclusive != 1 {
		t.Errorf("summary %+v", res.Summary)
	}
}

// current is the source of the mutant the runner is running now.
func (r *mutRunner) current() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.Seen) == 0 {
		return ""
	}
	return r.Seen[len(r.Seen)-1]
}
