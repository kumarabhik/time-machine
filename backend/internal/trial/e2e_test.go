package trial

// Spec task 7.8: the whole loop through the real worker and queue, on a real database, with a fake
// agent service and a fake case runner. Each attempt is judged by the real Judge.

import (
	"context"
	"strings"
	"testing"

	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/worker"
)

// drain runs the worker until the queue is empty and returns how many jobs it ran.
func (fx *fixture) drain() int {
	fx.t.Helper()
	ctx := context.Background()
	if _, err := queue.Enqueue(ctx, fx.pool, queue.NewJob{InvestigationID: "inv_1", Type: Job, IdempotencyKey: "trial:inv_1"}); err != nil {
		fx.t.Fatal(err)
	}
	w := &worker.Worker{Queue: &queue.Queue{Pool: fx.pool}, ID: "w1", Handlers: map[string]worker.Handler{Job: fx.deps.Handler()}}
	n := 0
	for ; n < 30; n++ {
		did, err := w.RunOnce(ctx)
		if err != nil {
			fx.t.Fatalf("worker: %v", err)
		}
		if !did {
			return n
		}
	}
	fx.t.Fatal("the worker did not drain the queue in 30 jobs")
	return n
}

func (fx *fixture) verdictList() string {
	return fx.scalar(`SELECT string_agg(attempt_number || ':' || verdict, ',' ORDER BY attempt_number) FROM verdicts`)
}

func buggyThenGood(marker string) func(int) []patch.Edit {
	return func(attempt int) []patch.Edit {
		if attempt == 1 {
			return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: "return n * 0 // " + marker}}
		}
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: goodReplace}}
	}
}

func TestE2E_AFakeFixIsGuiltyThenTheRealFixIsProven(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = buggyThenGood("BUGGY_ALL")
	jobs := fx.drain()

	if got := fx.verdictList(); got != "1:GUILTY,2:PROVEN" {
		t.Fatalf("verdicts = %s", got)
	}
	if fx.status() != "COMPLETED" {
		t.Errorf("status = %s", fx.status())
	}
	if got := fx.scalar(`SELECT string_agg(status, ',' ORDER BY attempt_number) FROM patches`); got != "VERIFIED,VERIFIED" {
		t.Errorf("patch statuses = %s", got)
	}
	// defense, prosecute, verify (GUILTY), defense, verify (PROVEN)
	if jobs != 5 {
		t.Errorf("%d jobs ran, want 5", jobs)
	}
	if n := len(fx.agents.callsOf("defense")); n != 2 {
		t.Errorf("%d Defense calls", n)
	}
	if n := len(fx.agents.callsOf("prosecutor")); n != 1 {
		t.Errorf("%d Prosecutor calls: the case set is frozen once", n)
	}
	if len(fx.runner.Reqs) != 2 {
		t.Errorf("%d runner calls", len(fx.runner.Reqs))
	}
	second := fields(t, fx.agents.callsOf("defense")[1])
	if !strings.Contains(string(second["feedback"]), "R0") {
		t.Errorf("feedback for attempt 2 = %s: it names the failing case", second["feedback"])
	}
	if got := fx.scalar(`SELECT candidate_verdict FROM investigations WHERE id = 'inv_1'`); got != "PROVEN" {
		t.Errorf("candidate_verdict = %q", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM jobs WHERE status <> 'COMPLETED'`); got != "0" {
		t.Errorf("%s jobs were not completed", got)
	}
	if got := fx.scalar(`SELECT test_set_hash FROM verdicts WHERE attempt_number = 1`); got != fx.scalar(`SELECT test_set_hash FROM verdicts WHERE attempt_number = 2`) {
		t.Error("both attempts are judged against the same frozen case set")
	}
	if v := fx.events("verdict"); len(v) != 2 {
		t.Errorf("%d verdict events", len(v))
	}
}

func TestE2E_ThreeGuiltyAttemptsEndUnresolvedWithEveryVerdictKept(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = edits("BUGGY_ALL")
	fx.drain()
	if got := fx.verdictList(); got != "1:GUILTY,2:GUILTY,3:GUILTY" {
		t.Errorf("verdicts = %s", got)
	}
	if fx.status() != "UNRESOLVED" {
		t.Errorf("status = %s", fx.status())
	}
	if got := fx.scalar(`SELECT count(*) FROM patches`); got != "3" {
		t.Errorf("%s patches kept", got)
	}
	if n := len(fx.agents.callsOf("defense")); n != 3 {
		t.Errorf("%d Defense calls, want 3 (max_patch_attempts)", n)
	}
}

func TestE2E_UnprovenEndsTheLoopWithoutAnotherAttempt(t *testing.T) {
	fx := newFixture(t)
	fx.runner.Tweak = func(c judge.Case, _ int, o *replayengine.ScenarioOutcome) {
		if c.Suite == judge.SuiteHoldout {
			o.Host.Samples = 0 // no host samples: a missing observation
		}
	}
	fx.drain()
	if got := fx.verdictList(); got != "1:UNPROVEN" {
		t.Errorf("verdicts = %s", got)
	}
	if fx.status() != "COMPLETED" || len(fx.agents.callsOf("defense")) != 1 {
		t.Errorf("status %s, %d Defense calls", fx.status(), len(fx.agents.callsOf("defense")))
	}
}

func TestE2E_APolicyRejectedFirstPatchThenAGoodOneIsProven(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = func(attempt int) []patch.Edit {
		if attempt == 1 {
			return []patch.Edit{{Path: "svc/handler_test.go", Search: "package svc", Replace: "package svc // weakened"}} // G6
		}
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: goodReplace}}
	}
	fx.drain()
	if got := fx.verdictList(); got != "1:GUILTY,2:PROVEN" {
		t.Fatalf("verdicts = %s", got)
	}
	if got := fx.scalar(`SELECT string_agg(status, ',' ORDER BY attempt_number) FROM patches`); got != "REJECTED_POLICY,VERIFIED" {
		t.Errorf("patch statuses = %s", got)
	}
	if len(fx.runner.Reqs) != 1 {
		t.Errorf("%d runner calls: the rejected patch never ran", len(fx.runner.Reqs))
	}
	if got := fx.scalar(`SELECT document->>'test_set_hash' FROM verdicts WHERE attempt_number = 1`); got != "" {
		t.Logf("note: unexpected top-level key: %q", got)
	}
	if fx.scalar(`SELECT document->'hashes'->>'test_set_hash' FROM verdicts WHERE attempt_number = 1`) == "" {
		t.Error("the verdict of a rejected patch still names a case-set hash (the empty set's)")
	}
	if a, b := fx.scalar(`SELECT test_set_hash FROM verdicts WHERE attempt_number = 1`), fx.scalar(`SELECT test_set_hash FROM verdicts WHERE attempt_number = 2`); a == b {
		t.Error("the first verdict was issued before any case was frozen: it names the empty set, not the later one")
	}
}
