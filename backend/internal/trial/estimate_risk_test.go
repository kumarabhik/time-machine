package trial

// Edge-case audit (docs/EDGE_CASE_AUDIT.md) E1 to E5: the attempt estimate never trusts a stored
// measurement it cannot read, never overflows into a small number, and its boundary is pinned.

import (
	"context"
	"testing"
	"time"
)

// badRun stores a BASELINE run whose outcome carries the given raw duration_ms JSON.
func (fx *fixture) badRun(id, rawDuration string) {
	fx.t.Helper()
	if _, err := fx.pool.Exec(context.Background(), `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, outcome, completed_at)
		VALUES ($1, 'man_1', 1, 'BASELINE', 'COMPLETED', 'w1', 1, jsonb_build_object('duration_ms', $2::jsonb), now())`, id, rawDuration); err != nil {
		fx.t.Fatal(err)
	}
}

// E3: a duration that is not a non-negative integer is not a measurement. It is skipped, the
// stage does not crash, and the valid measurements still decide.
func TestEstimate_ARunWithoutAValidDurationIsNotAMeasurement(t *testing.T) {
	for name, raw := range map[string]string{"a string": `"abc"`, "a negative number": `-5000`, "a fraction": `1.5`, "null": `null`, "an object": `{"ms":1}`} {
		t.Run(name+" alone gives no estimate", func(t *testing.T) {
			fx := newFixture(t)
			fx.badRun("run_bad", raw)
			if h, c := fx.stage(StageDefense); h != nil || c != nil {
				t.Fatalf("stage: handler %v, commit %v; a bad stored value must not crash the stage", h, c)
			}
			if fx.status() == "UNRESOLVED" || len(fx.agents.callsOf("defense")) != 1 {
				t.Errorf("status %s: with no valid measurement there is no estimate, so the attempt starts", fx.status())
			}
		})
	}
	t.Run("next to a valid one, the valid one decides", func(t *testing.T) {
		fx := newFixture(t)
		fx.badRun("run_bad", `"abc"`)
		fx.measuredRun("run_ok", 20_000) // 21 × 20 s + 60 s = 480 s > 470 s left
		fx.mustStage(StageDefense)
		fx.wantEstimateStop(t)
	})
}

// E4: a huge stored duration saturates the estimate; it never overflows into a small or negative
// number that would let an attempt start.
func TestEstimate_AHugeDurationNeverOverflowsIntoAStart(t *testing.T) {
	for name, ms := range map[string]string{"1e15 ms": `1000000000000000`, "max int64": `9223372036854775807`} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			fx.badRun("run_huge", ms)
			fx.mustStage(StageDefense)
			fx.wantEstimateStop(t)
		})
	}
	t.Run("a huge previous verify duration", func(t *testing.T) {
		fx := newFixture(t)
		attemptOneGuilty(t, fx, time.Second, time.Second)
		if _, err := fx.pool.Exec(context.Background(), `UPDATE investigation_events SET payload = jsonb_set(payload, '{verify_ms}', '9223372036854775807')
			WHERE investigation_id = 'inv_1' AND event_type = 'verdict'`); err != nil {
			t.Fatal(err)
		}
		fx.mustStage(StageDefense)
		fx.wantEstimateStop(t)
	})
}

// E5: a negative verify duration (a clock that went backwards) is not a measurement; the
// estimate falls back to the measured runs.
func TestEstimate_ANegativeVerifyDurationIsNotUsed(t *testing.T) {
	fx := newFixture(t)
	attemptOneGuilty(t, fx, time.Second, time.Second)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigation_events SET payload = jsonb_set(payload, '{verify_ms}', '-100000000')
		WHERE investigation_id = 'inv_1' AND event_type = 'verdict'`); err != nil {
		t.Fatal(err)
	}
	// The fallback is at least the 60 s agent deadline (DEC-069: the median measured run, here 0 s
	// from the fake runner, times the runs, plus the deadline), so 50 s left must not fit. If the
	// negative value were used, the estimate would be negative and the attempt would start.
	fx.setElapsed(480*time.Second - 50*time.Second)
	fx.mustStage(StageDefense)
	fx.wantEstimateStop(t)
}

// E1 and E2: an estimate exactly equal to the time left starts; an investigation with no start
// time has no estimate.
func TestEstimate_TheBoundaryAndAMissingStartTime(t *testing.T) {
	t.Run("an estimate equal to the time left starts", func(t *testing.T) {
		fx := newFixture(t)
		attemptOneGuilty(t, fx, 40*time.Second, time.Second)
		fx.setElapsed(480*time.Second - 100*time.Second) // 40 s + 60 s = 100 s
		fx.mustStage(StageDefense)
		if fx.status() == "UNRESOLVED" || len(fx.agents.callsOf("defense")) != 2 {
			t.Errorf("status %s: an estimate equal to the time left fits", fx.status())
		}
	})
	t.Run("one second more does not", func(t *testing.T) {
		fx := newFixture(t)
		attemptOneGuilty(t, fx, 40*time.Second, time.Second)
		fx.setElapsed(480*time.Second - 99*time.Second)
		fx.mustStage(StageDefense)
		fx.wantEstimateStop(t)
	})
	t.Run("no start time", func(t *testing.T) {
		fx := newFixture(t)
		fx.measuredRun("run_base", 1_000_000)
		if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET started_at = NULL WHERE id = 'inv_1'`); err != nil {
			t.Fatal(err)
		}
		fx.mustStage(StageDefense)
		if fx.status() == "UNRESOLVED" {
			t.Error("with no start time there is no time cap to estimate against")
		}
	})
}
