package judge

import "testing"

// Result.Runs is the Judge's reading of every run, one entry per input run in input order, so the
// trial can store one test_executions row per run (J03, R4.5, design §28.8). It never changes a
// case or the verdict; it only exposes what the Judge already decided per run.
func TestEvaluate_ReportsEveryRun(t *testing.T) {
	w := createWorld(t, 422)

	t.Run("a passing world: every run PASS, identity kept", func(t *testing.T) {
		in := w.input()
		r := Evaluate(in)
		if len(r.Runs) != len(in.Runs) {
			t.Fatalf("%d run results for %d runs", len(r.Runs), len(in.Runs))
		}
		for i, rr := range r.Runs {
			src := in.Runs[i]
			if rr.Suite != src.Suite || rr.CaseID != src.CaseID || rr.Repeat != src.Repeat {
				t.Errorf("run %d is %s/%s/%d, want %s/%s/%d (input order)", i, rr.Suite, rr.CaseID, rr.Repeat, src.Suite, src.CaseID, src.Repeat)
			}
			if rr.State != Pass || rr.OutcomeClass == "" {
				t.Errorf("run %s/%s/%d: state %q class %q", rr.Suite, rr.CaseID, rr.Repeat, rr.State, rr.OutcomeClass)
			}
		}
	})

	t.Run("a failing case: its runs FAIL with the failure", func(t *testing.T) {
		in := w.input()
		patchRuns(&in, inCase("PT1"), func(o *O) { respond(o, 403, errBody("FORBIDDEN")) })
		r := Evaluate(in)
		n := 0
		for _, rr := range r.Runs {
			if rr.CaseID != "PT1" {
				continue
			}
			n++
			if rr.State != Fail || len(rr.Failures) == 0 {
				t.Errorf("PT1 repeat %d: state %q failures %v", rr.Repeat, rr.State, rr.Failures)
			}
		}
		if n != RepeatsPerCase {
			t.Errorf("%d PT1 run results, want %d", n, RepeatsPerCase)
		}
		if r.Verdict.Verdict != Guilty {
			t.Errorf("verdict = %s: exposing runs must not change it", r.Verdict.Verdict)
		}
	})

	t.Run("an unusable case: every run carries the case's state, never PASS", func(t *testing.T) {
		in := w.input()
		in.Pins.Contract = false
		r := Evaluate(in)
		if len(r.Runs) != len(in.Runs) {
			t.Fatalf("%d run results for %d runs", len(r.Runs), len(in.Runs))
		}
		for _, rr := range r.Runs {
			if rr.State != Errored {
				t.Errorf("run %s/%s/%d: state %q, want ERROR (contract pin false)", rr.Suite, rr.CaseID, rr.Repeat, rr.State)
			}
		}
	})

	t.Run("a run of no listed case is reported as MISSING", func(t *testing.T) {
		in := w.input()
		stray := in.Runs[0]
		stray.CaseID = "P99"
		in.Runs = append(in.Runs, stray)
		r := Evaluate(in)
		got := r.Runs[len(r.Runs)-1]
		if got.CaseID != "P99" || got.State != Missing {
			t.Errorf("stray run = %+v, want P99 MISSING", got)
		}
	})
}
