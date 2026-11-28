package caserun

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/trial"
)

// The reaper and stages.RunActive tie a run to its job only in this shape (stages.jobRun).
var jobRun = regexp.MustCompile(`^job_[0-9a-f]{16}(_[a-z0-9]+)?$`)

type fakeSlot struct {
	f     *fakeEngine
	runID string
	cases []string
	dieAt string // a case whose run kills the app
	dead  bool
}

func (s *fakeSlot) Run(_ context.Context, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	if s.dead {
		return replayengine.ScenarioOutcome{}, replayengine.ErrSlotDead
	}
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	if err := s.f.failAt[sc.ID]; err != nil {
		return replayengine.ScenarioOutcome{}, err
	}
	s.cases = append(s.cases, sc.ID)
	out := replayengine.ScenarioOutcome{AppState: sandbox.ContainerState{Running: true}}
	if sc.ID == s.f.dieAt && !s.f.died {
		s.f.died, s.dead = true, true
		out.AppState.Running = false
	}
	return out, nil
}

func (s *fakeSlot) Close(context.Context) error {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.closed = append(s.f.closed, s.runID)
	return nil
}

type fakeEngine struct {
	mu          sync.Mutex
	unsupported bool
	slots       []*fakeSlot
	fresh       []string // restart mode: run IDs
	closed      []string
	failAt      map[string]error
	dieAt       string
	died        bool
}

func (f *fakeEngine) OpenSlot(spec replayengine.SlotSpec) (slot, error) {
	if f.unsupported {
		return nil, replayengine.ErrSlotUnsupported
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &fakeSlot{f: f, runID: spec.RunID}
	f.slots = append(f.slots, s)
	return s, nil
}

func (f *fakeEngine) ReplayScenario(_ context.Context, _ project.Registration, _ string, _ map[string][]byte, runID string, _ int, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fresh = append(f.fresh, runID)
	return replayengine.ScenarioOutcome{AppState: sandbox.ContainerState{Running: true}}, nil
}

func testRequest(n int) trial.RunRequest {
	cases := []judge.Case{{Suite: judge.SuiteReplay, CaseID: "R0"}}
	for i := 1; i < n; i++ {
		cases = append(cases, judge.Case{Suite: judge.SuiteAdversarial, CaseID: fmt.Sprintf("P%d", i)})
	}
	for i := range cases {
		cases[i].Steps = []judge.CaseStep{{Request: judge.CaseRequest{Method: "POST", Path: "/api/payments", Body: []byte(`{}`)}}}
	}
	var m manifest.Manifest
	m.ExecutionPolicy.RepeatsPerCase = 3
	m.Determinism.FrozenTime = "2026-11-24T11:32:04Z"
	m.Determinism.RNGSeed = 42
	reg := project.Registration{Service: "payment-service"}
	reg.Database.IdleRecheckMS = 1000
	return trial.RunRequest{
		Lease:    &queue.Lease{JobID: "job_0123456789abcdef", InvestigationID: "inv_x", Token: 3},
		Reg:      reg,
		Manifest: m, Commit: "08aef5cc0c72", Cases: cases,
	}
}

func newRunner(f *fakeEngine) *Runner {
	return &Runner{
		engine: f,
		Plans:  func(manifest.Manifest) (*mockrec.Plan, error) { return &mockrec.Plan{}, nil },
		Base:   func(context.Context, trial.RunRequest, string) ([]byte, bool, error) { return nil, false, nil },
	}
}

func scenarioIDs(f *fakeEngine) map[string][]string {
	out := map[string][]string{}
	for _, s := range f.slots {
		out[s.runID] = s.cases
	}
	return out
}

// Design §35.2 rules 1 and 3: one sandbox per slot per repeat; each case runs 3 times; repeat 1
// runs the cases in the given order, repeat 2 in reverse, repeat 3 in a seeded shuffle.
func TestRunnerReusesOneSandboxPerSlotPerRepeat(t *testing.T) {
	f := &fakeEngine{}
	req := testRequest(9)
	runs, err := newRunner(f).Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 27 {
		t.Fatalf("runs = %d, want 9 cases x 3 repeats", len(runs))
	}
	seen := map[string]int{}
	for _, r := range runs {
		seen[fmt.Sprintf("%s/%s/%d", r.Suite, r.CaseID, r.Repeat)]++
	}
	for _, c := range req.Cases {
		for rep := 1; rep <= 3; rep++ {
			if seen[fmt.Sprintf("%s/%s/%d", c.Suite, c.CaseID, rep)] != 1 {
				t.Errorf("%s repeat %d ran %d times", c.CaseID, rep, seen[fmt.Sprintf("%s/%s/%d", c.Suite, c.CaseID, rep)])
			}
		}
	}
	if len(f.slots) != 6 || len(f.fresh) != 0 {
		t.Fatalf("slots = %d, fresh sandboxes = %d; want 2 slots x 3 repeats and none fresh", len(f.slots), len(f.fresh))
	}
	ids := map[string]bool{}
	for _, s := range f.slots {
		if !jobRun.MatchString(s.runID) || ids[s.runID] {
			t.Errorf("slot run ID %q must be unique and match the job-run shape", s.runID)
		}
		ids[s.runID] = true
	}
	if len(f.closed) != 6 {
		t.Errorf("closed %d slots, want 6", len(f.closed))
	}

	// Rotation: the order in which a repeat's cases ran, merged over its two slots by index.
	order := func(rep int) []string {
		var got []string
		per := scenarioIDs(f)
		a, b := per[fmt.Sprintf("job_0123456789abcdef_s1r%d", rep)], per[fmt.Sprintf("job_0123456789abcdef_s2r%d", rep)]
		for i := 0; i < max(len(a), len(b)); i++ {
			if i < len(a) {
				got = append(got, caseOf(a[i]))
			}
			if i < len(b) {
				got = append(got, caseOf(b[i]))
			}
		}
		return got
	}
	given := []string{"R0", "P1", "P2", "P3", "P4", "P5", "P6", "P7", "P8"}
	if o := order(1); !slices.Equal(o, given) {
		t.Errorf("repeat 1 order %v, want %v", o, given)
	}
	rev := slices.Clone(given)
	slices.Reverse(rev)
	if o := order(2); !slices.Equal(o, rev) {
		t.Errorf("repeat 2 order %v, want %v", o, rev)
	}
	o3 := order(3)
	if slices.Equal(o3, given) || slices.Equal(o3, rev) {
		t.Errorf("repeat 3 order %v must be a shuffle", o3)
	}
	sorted := slices.Clone(o3)
	sort.Strings(sorted)
	want := slices.Clone(given)
	sort.Strings(want)
	if !slices.Equal(sorted, want) {
		t.Errorf("repeat 3 must run every case once: %v", o3)
	}
	// Seeded: the same investigation gives the same shuffle.
	f2 := &fakeEngine{}
	if _, err := newRunner(f2).Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(scenarioIDs(f2)["job_0123456789abcdef_s1r3"], scenarioIDs(f)["job_0123456789abcdef_s1r3"]) {
		t.Error("the shuffle must be deterministic for one investigation")
	}
}

// caseOf reads the case ID back from a scenario ID (<case>r<repeat>).
func caseOf(scenarioID string) string {
	m := regexp.MustCompile(`^(.*)r[0-9]+$`).FindStringSubmatch(scenarioID)
	if m == nil {
		return scenarioID
	}
	return m[1]
}

// Rule 4 and DEC-048: a stateful candidate, or a service that declares no idle re-check, runs
// restart per case: a fresh sandbox per run, never a reused one.
func TestRunnerRestartsPerCaseWhenReuseIsUnsafe(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*Runner, *fakeEngine, *trial.RunRequest)
	}{
		{"stateful candidate", func(r *Runner, _ *fakeEngine, req *trial.RunRequest) {
			req.Overlay = map[string][]byte{"payment/installment.go": []byte("package payment\n\nvar seen = map[int]bool{}\n")}
		}},
		{"no declared idle re-check", func(_ *Runner, _ *fakeEngine, req *trial.RunRequest) { req.Reg.Database.IdleRecheckMS = 0 }},
		{"the engine refuses reuse", func(_ *Runner, f *fakeEngine, _ *trial.RunRequest) { f.unsupported = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeEngine{}
			r, req := newRunner(f), testRequest(4)
			tc.mod(r, f, &req)
			runs, err := r.Run(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 12 || len(f.fresh) != 12 || len(f.slots) != 0 {
				t.Fatalf("runs %d, fresh sandboxes %d, slots %d; want 12, 12, 0", len(runs), len(f.fresh), len(f.slots))
			}
			ids := map[string]bool{}
			for _, id := range f.fresh {
				if !jobRun.MatchString(id) || ids[id] {
					t.Errorf("run ID %q must be unique and match the job-run shape", id)
				}
				ids[id] = true
			}
		})
	}
}

// A case that kills the app is recorded; the rest of that slot's cases continue on a new slot,
// so the crash is never charged to a later case.
func TestRunnerOpensANewSlotAfterTheAppDied(t *testing.T) {
	f := &fakeEngine{dieAt: "P2r1"}
	runs, err := newRunner(f).Run(context.Background(), testRequest(9))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 27 {
		t.Fatalf("runs = %d, want 27", len(runs))
	}
	if len(f.slots) != 7 {
		t.Fatalf("slots = %d, want 6 plus one replacement", len(f.slots))
	}
	if len(f.closed) != 7 {
		t.Errorf("closed %d slots, want 7", len(f.closed))
	}
}

// Infrastructure errors and budget stops are returned to the trial (retry or budget stop), never
// turned into case results, and every slot is closed.
func TestRunnerReturnsInfraErrorsAndClosesSlots(t *testing.T) {
	for _, want := range []error{sandbox.ErrInfra, sandbox.ErrAdmission} {
		f := &fakeEngine{failAt: map[string]error{"P3r2": fmt.Errorf("boom: %w", want)}}
		runs, err := newRunner(f).Run(context.Background(), testRequest(9))
		if !errors.Is(err, want) || runs != nil {
			t.Fatalf("Run = %d runs, %v; want no runs and %v", len(runs), err, want)
		}
		if len(f.closed) != len(f.slots) {
			t.Errorf("closed %d of %d slots", len(f.closed), len(f.slots))
		}
	}
}

// A manifest whose repeat count is not 3 is refused before anything runs (R4.1).
func TestRunnerRefusesOtherRepeatCounts(t *testing.T) {
	f := &fakeEngine{}
	req := testRequest(3)
	req.Manifest.ExecutionPolicy.RepeatsPerCase = 2
	if _, err := newRunner(f).Run(context.Background(), req); err == nil || len(f.slots)+len(f.fresh) != 0 {
		t.Fatalf("err = %v, sandboxes %d; want a refusal before any run", err, len(f.slots)+len(f.fresh))
	}
}

// J10: the certificate records the seed repeat 3 is ordered with, so the runner reports the very
// seed its order uses, and the trial can read it.
func TestRunnerReportsTheSeedOfRepeat3(t *testing.T) {
	var r trial.CaseRunner = newRunner(&fakeEngine{})
	s, ok := r.(trial.SeedReporter)
	if !ok {
		t.Fatal("caserun.Runner does not implement trial.SeedReporter")
	}
	if s.ShuffleSeed("inv_a") != ShuffleSeed("inv_a") {
		t.Error("the reported seed is not the one repeat 3 is ordered with")
	}
	if s.ShuffleSeed("inv_a") == s.ShuffleSeed("inv_b") {
		t.Error("two investigations share a seed")
	}
}

// §35.2 rule 4: the report names the mode that ran, and why, including a fall back to restart per
// case that happened during the run.
func TestRunnerReportsTheModeThatRan(t *testing.T) {
	for _, tc := range []struct {
		name, mode, why string
		mod             func(*fakeEngine, *trial.RunRequest)
	}{
		{"stateless candidate", "slot", "", func(*fakeEngine, *trial.RunRequest) {}},
		{"stateful candidate", "restart", "package-level", func(_ *fakeEngine, req *trial.RunRequest) {
			req.Overlay = map[string][]byte{"payment/installment.go": []byte("package payment\n\nvar seen = map[int]bool{}\n")}
		}},
		{"no declared idle re-check", "restart", "idle_recheck_ms", func(_ *fakeEngine, req *trial.RunRequest) { req.Reg.Database.IdleRecheckMS = 0 }},
		{"the engine refuses reuse during the run", "restart", "refused", func(f *fakeEngine, _ *trial.RunRequest) { f.unsupported = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeEngine{}
			r, req := newRunner(f), testRequest(4)
			tc.mod(f, &req)
			var rr trial.ReportingRunner = r
			runs, rep, err := rr.RunReported(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 12 {
				t.Fatalf("%d runs", len(runs))
			}
			if rep.Mode != tc.mode || !strings.Contains(rep.Reason, tc.why) {
				t.Errorf("report = %+v, want mode %s with a reason naming %q", rep, tc.mode, tc.why)
			}
			if tc.mode == "slot" && rep.Reason == "" {
				t.Error("the slot mode also says what it is")
			}
		})
	}
}

// Edge-case audit L2: a candidate that does not compile fails the first case of a slot; the
// runner hands the *sandbox.BuildError up unchanged, so the trial judges it GUILTY.
func TestRunnerPassesACompileErrorUpUnchanged(t *testing.T) {
	be := &sandbox.BuildError{Output: "payment/installment.go:17:23: cannot use"}
	f := &fakeEngine{failAt: map[string]error{"R0r1": fmt.Errorf("replayengine: start: %w", be)}}
	runs, err := newRunner(f).Run(context.Background(), testRequest(4))
	var got *sandbox.BuildError
	if runs != nil || !errors.As(err, &got) || got.Output != be.Output || errors.Is(err, sandbox.ErrInfra) {
		t.Fatalf("Run = %d runs, %v; want no runs and the BuildError", len(runs), err)
	}
	if len(f.closed) != len(f.slots) {
		t.Errorf("closed %d of %d slots", len(f.closed), len(f.slots))
	}
}
