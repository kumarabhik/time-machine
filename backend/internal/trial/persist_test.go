package trial

import (
	"strconv"
	"strings"
	"testing"
)

// J03 (spec task 5.5, design §28.8, §33.18): every run the case runner returns is stored as one
// CANDIDATE sandbox run and one test execution, in the verify stage's completion transaction, with
// the lease's generation and fencing token, so cleanup and audit can name each run exactly.
func TestVerify_StoresOneCandidateRunAndOneExecutionPerRun(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "PROVEN" {
		t.Fatalf("verdict = %q", got)
	}
	want := 3 * len(fx.runner.Reqs[0].Cases)
	count := func(sql string) int {
		t.Helper()
		n, err := strconv.Atoi(fx.scalar(sql))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM sandbox_runs WHERE run_type = 'CANDIDATE'`); n != want {
		t.Fatalf("%d CANDIDATE sandbox runs, want %d (3 per case)", n, want)
	}
	if n := count(`SELECT count(*) FROM test_executions`); n != want {
		t.Errorf("%d test executions, want %d", n, want)
	}
	patchID := fx.scalar(`SELECT id FROM patches WHERE attempt_number = 1`)
	if n := count(`SELECT count(*) FROM sandbox_runs WHERE run_type = 'CANDIDATE' AND (patch_id IS DISTINCT FROM '` + patchID + `'
		OR manifest_id <> 'man_1' OR generation <> 1 OR fencing_token <> 1 OR worker_id <> 'w1' OR status <> 'COMPLETED'
		OR commit_sha <> '` + baseCommit + `' OR completed_at IS NULL OR resource_usage IS NULL OR outcome->'duration_ms' IS NULL)`); n != 0 {
		t.Errorf("%d CANDIDATE runs lack the patch, manifest, lease generation and token, commit, host report or duration", n)
	}
	if n := count(`SELECT count(*) FROM (SELECT suite, case_id FROM test_executions GROUP BY suite, case_id
		HAVING count(*) <> 3 OR count(DISTINCT repeat_no) <> 3) bad`); n != 0 {
		t.Errorf("%d cases do not have exactly repeats 1, 2 and 3", n)
	}
	if n := count(`SELECT count(*) FROM test_executions WHERE state <> 'PASS' OR outcome_class = ''`); n != 0 {
		t.Errorf("%d executions of a PROVEN attempt are not PASS or have no outcome class", n)
	}
	for _, suite := range []string{"replay", "protected", "adversarial", "holdout"} {
		if n := count(`SELECT count(*) FROM test_executions WHERE suite = '` + suite + `'`); n == 0 {
			t.Errorf("no %s executions stored", suite)
		}
	}
	// Q04 / U05: each run stores the observers' view (runview); a holdout run never row values
	if n := count(`SELECT count(*) FROM sandbox_runs r JOIN test_executions x ON x.run_id = r.id
		WHERE x.suite <> 'holdout' AND (jsonb_typeof(r.outcome->'db_changes') <> 'array' OR r.outcome->'mock_calls'->'counts' IS NULL
		OR jsonb_typeof(r.outcome->'steps') <> 'array')`); n != 0 {
		t.Errorf("%d visible runs lack their row changes, mock counts or steps", n)
	}
	if n := count(`SELECT count(*) FROM sandbox_runs r JOIN test_executions x ON x.run_id = r.id
		WHERE x.suite = 'holdout' AND r.outcome ? 'db_changes'`); n != 0 {
		t.Errorf("%d holdout runs store row changes; they are sealed (R8.5)", n)
	}
	if n := count(`SELECT count(*) FROM sandbox_runs r JOIN test_executions x ON x.run_id = r.id
		WHERE x.suite = 'protected' AND jsonb_array_length(r.outcome->'db_changes') = 0`); n == 0 {
		t.Error("PT2 (invalid n) changes no row: that observation must be stored as an empty list, not left out")
	}
}

// A failing run stores FAIL with its failure kinds. A holdout's row names only the kind, never
// the detail, so no stored text can describe a sealed input (R8.5).
func TestVerify_FailingRunsAreStoredAndHoldoutRowsCarryKindsOnly(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = edits("BUGGY_HOLDOUT")
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "GUILTY" {
		t.Fatalf("verdict = %q", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite = 'holdout' AND state = 'FAIL'`); got == "0" {
		t.Fatal("the failing holdout runs are not stored as FAIL")
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite = 'holdout' AND failures::text LIKE '%detail%'`); got != "0" {
		t.Errorf("%s holdout rows carry failure details; only kinds may be stored", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite = 'holdout' AND jsonb_array_length(failures) = 0 AND state = 'FAIL'`); got != "0" {
		t.Errorf("%s failing holdout rows carry no failure kind", got)
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions WHERE suite <> 'holdout' AND state <> 'PASS'`); got != "0" {
		t.Errorf("%s visible runs are not PASS although only the holdouts are buggy", got)
	}
	text := fx.allText()
	for _, leak := range []string{"intent of H1", `"n":-5`, `"n":101`, `"n":100`} {
		if strings.Contains(text, leak) {
			t.Errorf("a holdout detail %q reached the stored runs (R8.5)", leak)
		}
	}
}
