package trial

// S09, design §35.2 rule 5, DEC-056: before an attempt the Clerk estimates its duration from this
// investigation's own measurements, and does not start an attempt that cannot finish inside the
// investigation's time cap. Attempt 1 uses the longest run measured so far × the runs it will
// need ÷ the sandboxes; later attempts use the measured duration of the previous verify stage.
// Both add the agent deadline. A stopped investigation is UNRESOLVED (budget), with the reason.

import (
	"context"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/replayengine"
)

// measuredRun stores a BASELINE run of the given duration, as the reproduce stage does.
func (fx *fixture) measuredRun(id string, ms int) {
	fx.t.Helper()
	if _, err := fx.pool.Exec(context.Background(), `INSERT INTO sandbox_runs (id, manifest_id, generation, run_type, status, worker_id, fencing_token, outcome, completed_at)
		VALUES ($1, 'man_1', 1, 'BASELINE', 'COMPLETED', 'w1', 1, jsonb_build_object('duration_ms', $2::int), now())`, id, ms); err != nil {
		fx.t.Fatal(err)
	}
}

// setElapsed moves the clock so that the investigation started elapsed ago.
func (fx *fixture) setElapsed(elapsed time.Duration) {
	fx.t.Helper()
	var started time.Time
	if err := fx.pool.QueryRow(context.Background(), `SELECT started_at FROM investigations WHERE id = 'inv_1'`).Scan(&started); err != nil {
		fx.t.Fatal(err)
	}
	fx.now = started.Add(elapsed)
}

func (fx *fixture) wantEstimateStop(t *testing.T) {
	t.Helper()
	if fx.status() != "UNRESOLVED" {
		t.Fatalf("status = %s, want UNRESOLVED (budget)", fx.status())
	}
	errs := fx.events("error")
	if len(errs) != 1 || errs[0]["kind"] != "budget" || errs[0]["resource"] != "attempt_estimate" {
		t.Fatalf("error events = %v", errs)
	}
	msg, _ := errs[0]["message"].(string)
	for _, want := range []string{"estimated", "remaining"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the reason %q does not say %q", msg, want)
		}
	}
}

func TestEstimate_AFirstAttemptThatCannotFinishIsNotStarted(t *testing.T) {
	fx := newFixture(t)
	fx.measuredRun("run_base", 20_000)
	// 1 replay + 2 protected + 8 adversarial (the cap, none frozen yet) + 3 holdouts = 14 cases,
	// 42 runs on 2 sandboxes: 21 × 20 s + the 60 s agent deadline = 480 s; 470 s remain.
	fx.mustStage(StageDefense)
	fx.wantEstimateStop(t)
	if n := len(fx.agents.callsOf("defense")); n != 0 {
		t.Errorf("%d Defense calls: an attempt that is not started sends nothing", n)
	}
	if got := fx.scalar(`SELECT count(*) FROM patches`); got != "0" {
		t.Errorf("%s patches stored", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM verdicts`); got != "0" {
		t.Errorf("%s verdicts: a budget stop issues none", got)
	}
}

func TestEstimate_AFirstAttemptThatFitsStarts(t *testing.T) {
	fx := newFixture(t)
	fx.measuredRun("run_base", 1_000) // 21 × 1 s + 60 s = 81 s; 470 s remain
	fx.mustStage(StageDefense)
	if fx.status() == "UNRESOLVED" || len(fx.agents.callsOf("defense")) != 1 {
		t.Fatalf("status %s, %d Defense calls: the attempt fits and must start", fx.status(), len(fx.agents.callsOf("defense")))
	}
}

func TestEstimate_WithNoMeasuredRunTheAttemptStarts(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	if len(fx.agents.callsOf("defense")) != 1 {
		t.Fatal("with nothing measured there is no estimate; the time cap still applies")
	}
}

// attemptOneGuilty runs attempt 1 to a GUILTY verdict whose verify stage takes verify on the
// injected clock, with one run that reports runMax (like the build inside a first case, ERR-045).
func attemptOneGuilty(t *testing.T, fx *fixture, verify, runMax time.Duration) {
	t.Helper()
	fx.agents.Edits = buggyThenGood("BUGGY_ALL")
	fx.measuredRun("run_base", 1_000)
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	calls := 0
	fx.runner.Tweak = func(_ judge.Case, _ int, o *replayengine.ScenarioOutcome) {
		calls++
		if calls == 1 {
			o.Duration = runMax
			fx.now = fx.now.Add(verify)
		}
	}
	fx.mustStage(StageVerify)
	fx.runner.Tweak = nil
	if got := fx.verdictList(); got != "1:GUILTY" || fx.status() != "GENERATING_PATCH" {
		t.Fatalf("verdicts %s, status %s", got, fx.status())
	}
}

func TestEstimate_TheVerifyStageRecordsItsMeasuredDuration(t *testing.T) {
	fx := newFixture(t)
	attemptOneGuilty(t, fx, 42*time.Second, time.Second)
	v := fx.events("verdict")
	if len(v) != 1 || v[0]["verify_ms"] != float64(42_000) {
		t.Fatalf("verdict events = %v, want verify_ms 42000 from the injected clock", v)
	}
}

func TestEstimate_ALaterAttemptUsesThePreviousVerifyDuration(t *testing.T) {
	// The longest single run was 147 s, but the whole verify stage took 42 s. The max-run formula
	// would ask for 18 × 147 s; DEC-056 asks for 42 s + 60 s = 102 s.
	t.Run("it fits", func(t *testing.T) {
		fx := newFixture(t)
		attemptOneGuilty(t, fx, 42*time.Second, 147*time.Second)
		fx.setElapsed(480*time.Second - 150*time.Second)
		fx.mustStage(StageDefense)
		if fx.status() == "UNRESOLVED" || len(fx.agents.callsOf("defense")) != 2 {
			t.Fatalf("status %s, %d Defense calls: 102 s fits in 150 s", fx.status(), len(fx.agents.callsOf("defense")))
		}
	})
	t.Run("it does not fit", func(t *testing.T) {
		fx := newFixture(t)
		attemptOneGuilty(t, fx, 42*time.Second, 147*time.Second)
		fx.setElapsed(480*time.Second - 90*time.Second)
		fx.mustStage(StageDefense)
		fx.wantEstimateStop(t)
		if n := len(fx.agents.callsOf("defense")); n != 1 {
			t.Errorf("%d Defense calls: attempt 2 must not start", n)
		}
		if got := fx.verdictList(); got != "1:GUILTY" {
			t.Errorf("verdicts = %s: the earlier verdict is kept and no new one is issued", got)
		}
	})
}
