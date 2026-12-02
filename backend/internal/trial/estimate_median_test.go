package trial

import (
	"context"
	"testing"
)

// ERR-063 (DEC-069): one cold run must not decide the first attempt's estimate. These are the five
// runs of inv_d48bd958e321a9ef, a G3 run refused on a warm stack: a 29.9 s baseline (cold) and four
// runs of 10 to 15 s. The fixture needs 42 runs on 2 sandboxes and has 470 s left. With the longest
// run, 21 x 29.9 s + 60 s = 687 s: refused. With the median, 21 x 10.8 s + 60 s = 286 s: it starts.
// The time cap still stops an attempt that runs long (UNRESOLVED, never a partial verdict).
func TestEstimate_TheFirstAttemptUsesTheMedianRunNotTheSlowest(t *testing.T) {
	fx := newFixture(t)
	for i, ms := range []int{29_855, 10_190, 10_610, 15_180, 10_752} {
		fx.measuredRun("run_"+string(rune('a'+i)), ms)
	}
	fx.mustStage(StageDefense)
	if fx.status() == "UNRESOLVED" || len(fx.agents.callsOf("defense")) != 1 {
		t.Fatalf("status %s, %d Defense calls, errors %v: the median estimate fits and the attempt must start",
			fx.status(), len(fx.agents.callsOf("defense")), fx.events("error"))
	}
}

// The median still refuses an attempt that cannot fit: most runs slow, one fast.
func TestEstimate_TheMedianStillRefusesAnAttemptThatCannotFit(t *testing.T) {
	fx := newFixture(t)
	for i, ms := range []int{1_000, 20_000, 21_000} { // median 20 s: 21 x 20 s + 60 s = 480 s > 470 s
		fx.measuredRun("run_"+string(rune('a'+i)), ms)
	}
	fx.mustStage(StageDefense)
	fx.wantEstimateStop(t)
	msg, _ := fx.events("error")[0]["message"].(string)
	if want := "median measured run"; !contains(msg, want) {
		t.Errorf("the reason %q does not say %q", msg, want)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A branching timeline's replay (P2-01) is not a measure of one attempt: five quick branches must
// not pull the median down and let an attempt start that cannot finish.
func TestEstimate_BranchRunsDoNotMoveTheMedian(t *testing.T) {
	fx := newFixture(t)
	for i, ms := range []int{20_000, 20_000, 20_000} {
		fx.measuredRun("run_"+string(rune('a'+i)), ms)
	}
	for i := 0; i < 5; i++ {
		if _, err := fx.pool.Exec(context.Background(), `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, outcome, completed_at)
			VALUES ($1, 'man_1', 1, 'BRANCH', 'COMPLETED', 'w1', 1, jsonb_build_object('duration_ms', 1000), now())`, "run_branch_"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	fx.mustStage(StageDefense)
	fx.wantEstimateStop(t) // median 20 s: 21 x 20 s + 60 s > 470 s; with the branches it would be 1 s and start
}
