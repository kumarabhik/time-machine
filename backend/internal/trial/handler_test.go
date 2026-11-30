package trial

// Spec task 7 (J05), requirements R6 and R8: the trial job. Real database, fake agent service and
// fake case runner (J03). Every stage commits its writes in one transaction, as the worker does.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
)

func edits(marker string) func(int) []patch.Edit {
	return func(int) []patch.Edit {
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: "return n * 0 // " + marker}}
	}
}

func fields(t *testing.T, c agentCall) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(c.Fields)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// toVerify moves a fixture to the point where the verify stage can run attempt 1.
func (fx *fixture) toVerify() {
	fx.t.Helper()
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if s := fx.status(); s != "VALIDATING" {
		fx.t.Fatalf("status %s, want VALIDATING", s)
	}
}

func (fx *fixture) allText() string {
	fx.t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT COALESCE(string_agg(payload::text, ' '), '') FROM investigation_events WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(coalesce(source,'') || coalesce(expected,'') || coalesce(observed,''), ' '), '') FROM evidence_ledger WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(document::text, ' '), '') FROM verdicts WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(edits::text || policy_violations::text || literal_warnings::text, ' '), '') FROM patches WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(payload::text, ' '), '') FROM jobs WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(case_json::text, ' '), '') FROM prosecutor_tests WHERE investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(coalesce(r.outcome::text,'') || coalesce(r.resource_usage::text,''), ' '), '') FROM sandbox_runs r
		  JOIN replay_manifests m ON m.id = r.manifest_id WHERE m.investigation_id = 'inv_1'`,
		`SELECT COALESCE(string_agg(x.case_id || x.outcome_class || x.failures::text, ' '), '') FROM test_executions x
		  JOIN sandbox_runs r ON r.id = x.run_id JOIN replay_manifests m ON m.id = r.manifest_id WHERE m.investigation_id = 'inv_1'`,
	} {
		b.WriteString(fx.scalar(q))
		b.WriteString("\n")
	}
	for _, c := range fx.agents.Calls {
		b.Write(js(c.Fields))
	}
	return b.String()
}

// ---- defense ------------------------------------------------------------------------------

func TestDefense_FirstAttemptAppliesThePatchAndQueuesTheProsecutor(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage("") // a job with no stage starts attempt 1 at defense
	if got := fx.scalar(`SELECT status FROM patches WHERE investigation_id = 'inv_1' AND attempt_number = 1`); got != "APPLIED" {
		t.Fatalf("patch status = %q", got)
	}
	if fx.scalar(`SELECT tree_hash FROM patches WHERE attempt_number = 1`) == "" || fx.scalar(`SELECT patch_hash FROM patches WHERE attempt_number = 1`) == "" {
		t.Error("an applied patch carries its tree hash and patch hash")
	}
	if got := fx.scalar(`SELECT base_commit FROM patches WHERE attempt_number = 1`); got != baseCommit {
		t.Errorf("base commit = %q", got)
	}
	if !strings.Contains(fx.scalar(`SELECT edits FROM patches WHERE attempt_number = 1`), goodReplace) {
		t.Error("the stored edits are the Defense's")
	}
	if got := fx.scalar(`SELECT provenance FROM patches WHERE attempt_number = 1`); got != "LIVE" {
		t.Errorf("patch provenance = %q", got)
	}
	if got := fx.jobStages(); !slices.Equal(got, []string{"prosecute"}) {
		t.Errorf("jobs = %v, want [prosecute]", got)
	}
	if fx.status() != "GENERATING_PATCH" {
		t.Errorf("status = %s: the state moves only when the case set is frozen", fx.status())
	}
	msgs := fx.events("agent_message")
	if len(msgs) != 1 || msgs[0]["role"] != "defense" || msgs[0]["_provenance"] != "LIVE" {
		t.Errorf("agent_message events = %v", msgs)
	}
	pe := fx.events("patch")
	if len(pe) != 1 || pe[0]["status"] != "APPLIED" || pe[0]["attempt"] != float64(1) {
		t.Errorf("patch events = %v", pe)
	}
}

func TestDefense_RecordedResponsesAreLabelledWithTheirOrigin(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Provenance = "REPLAY"
	fx.mustStage(StageDefense)
	msgs := fx.events("agent_message")
	if len(msgs) != 1 || msgs[0]["_provenance"] != "REPLAY" {
		t.Fatalf("agent_message = %v", msgs)
	}
	rec, _ := msgs[0]["recording"].(map[string]any)
	if rec["origin"] != "live-recorded" {
		t.Errorf("the recording origin must be shown: %v", msgs[0])
	}
	if got := fx.scalar(`SELECT provenance FROM patches WHERE attempt_number = 1`); got != "REPLAY" {
		t.Errorf("patch provenance = %q", got)
	}
}

func TestDefense_SendsOnlyHypothesesEditableFilesAndFeedback(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	calls := fx.agents.callsOf("defense")
	if len(calls) != 1 {
		t.Fatalf("%d defense calls", len(calls))
	}
	c, f := calls[0], fields(t, calls[0])
	if c.Attempt != 1 || c.Evidence != 0 || c.Candidate != "" {
		t.Errorf("call = %+v: attempt 1, no evidence list, no candidate", c)
	}
	keys := make([]string, 0)
	for k := range f {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"editable_files", "feedback", "hypotheses"}) {
		t.Errorf("fields = %v (R8.1)", keys)
	}
	var hyps []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(f["hypotheses"], &hyps)
	if len(hyps) != 2 || hyps[0].ID != "H1" || hyps[0].Status != "SUPPORTED" || hyps[1].ID != "H2" || hyps[1].Status != "SUSPECTED" {
		t.Errorf("hypotheses = %+v: by rank, the experimentally supported one is sent as SUPPORTED, the rejected one is not sent", hyps)
	}
	var files []struct{ Path, Content string }
	_ = json.Unmarshal(f["editable_files"], &files)
	var paths []string
	for _, x := range files {
		paths = append(paths, x.Path)
	}
	if !slices.Equal(paths, []string{"svc/handler.go", "svc/other.go"}) {
		t.Errorf("editable files = %v: only allowlisted, regular, non-blocked files", paths)
	}
	if files[0].Content != handlerGo {
		t.Errorf("the Defense sees the base commit's content: %q", files[0].Content)
	}
	if string(f["feedback"]) != "[]" {
		t.Errorf("feedback = %s on the first attempt", f["feedback"])
	}
}

func TestDefense_ARejectedPatchIsGuiltyAndAnotherAttemptIsQueued(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = func(attempt int) []patch.Edit {
		if attempt == 1 {
			return []patch.Edit{{Path: "go.mod", Search: "go 1.26", Replace: "go 1.27"}} // G9
		}
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: goodReplace}}
	}
	fx.mustStage(StageDefense)
	if got := fx.scalar(`SELECT status FROM patches WHERE attempt_number = 1`); got != "REJECTED_POLICY" {
		t.Fatalf("patch status = %q", got)
	}
	if fx.scalar(`SELECT tree_hash FROM patches WHERE attempt_number = 1`) != "" {
		t.Error("a rejected patch has no tree hash")
	}
	if !strings.Contains(fx.scalar(`SELECT policy_violations FROM patches WHERE attempt_number = 1`), "go.mod") {
		t.Error("the violation names the path")
	}
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "GUILTY" {
		t.Fatalf("verdict = %q, want GUILTY (policy)", got)
	}
	if got := fx.scalar(`SELECT document->'checks'->'patch_policy'->>'state' FROM verdicts WHERE attempt_number = 1`); got != "FAIL" {
		t.Errorf("patch_policy = %q", got)
	}
	if got := fx.scalar(`SELECT document->'forbidden_edits'->>0 FROM verdicts WHERE attempt_number = 1`); got != "go.mod" {
		t.Errorf("forbidden_edits = %q", got)
	}
	if got := fx.scalar(`SELECT candidate_verdict FROM investigations WHERE id = 'inv_1'`); got != "GUILTY" {
		t.Errorf("investigation candidate_verdict = %q", got)
	}
	if got := fx.jobStages(); !slices.Equal(got, []string{"defense"}) {
		t.Errorf("jobs = %v, want another defense", got)
	}
	if fx.status() != "GENERATING_PATCH" {
		t.Errorf("status = %s", fx.status())
	}
	if len(fx.runner.Reqs) != 0 {
		t.Error("nothing runs for a rejected patch (R2.4)")
	}
	// the next attempt hears why
	fx.mustStage(StageDefense)
	second := fields(t, fx.agents.callsOf("defense")[1])
	if !strings.Contains(string(second["feedback"]), "go.mod") {
		t.Errorf("feedback for attempt 2 = %s: it must carry the violation (R2.10)", second["feedback"])
	}
	if got := fx.scalar(`SELECT attempt_number FROM patches ORDER BY attempt_number DESC LIMIT 1`); got != "2" {
		t.Errorf("latest patch attempt = %q", got)
	}
	if got := fx.scalar(`SELECT parent_attempt_id IS NOT NULL FROM patches WHERE attempt_number = 2`); got != "true" {
		t.Error("attempt 2 names attempt 1 as its parent")
	}
}

func TestDefense_ARejectedPatchOnTheLastAttemptIsUnresolved(t *testing.T) {
	fx := newFixture(t)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET max_patch_attempts = 1 WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	fx.agents.Edits = func(int) []patch.Edit { return []patch.Edit{{Path: "Dockerfile", Search: "a", Replace: "b"}} }
	fx.mustStage(StageDefense)
	if fx.status() != "UNRESOLVED" {
		t.Errorf("status = %s, want UNRESOLVED", fx.status())
	}
	if fx.scalar(`SELECT count(*) FROM verdicts`) != "1" || len(fx.jobStages()) != 0 {
		t.Error("the verdict is kept and no further job is queued")
	}
}

func TestDefense_WithAFrozenSetGoesStraightToValidating(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify() // attempt 1: defense, prosecute
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET status = 'GENERATING_PATCH', version = version + 1 WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	fx.mustStage(StageDefense) // attempt 2: the case set is already frozen
	if fx.status() != "VALIDATING" {
		t.Errorf("status = %s, want VALIDATING", fx.status())
	}
	if got := fx.jobStages(); !slices.Equal(got, []string{"prosecute", "verify", "verify"}) {
		t.Errorf("jobs = %v: attempt 2 verifies against the frozen cases and never calls the Prosecutor again", got)
	}
	if len(fx.agents.callsOf("prosecutor")) != 1 {
		t.Error("the Prosecutor is called once per investigation")
	}
}

// ---- prosecute ----------------------------------------------------------------------------

func TestProsecute_FreezesTheCasesAndMovesToValidating(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if fx.status() != "VALIDATING" {
		t.Fatalf("status = %s", fx.status())
	}
	if got := fx.scalar(`SELECT count(*) FROM prosecutor_tests WHERE status = 'accepted'`); got != "6" {
		t.Errorf("%s accepted cases", got)
	}
	if got := fx.jobStages(); !slices.Equal(got, []string{"prosecute", "verify"}) {
		t.Errorf("jobs = %v", got)
	}
	msgs := fx.events("agent_message")
	if len(msgs) != 2 || msgs[1]["role"] != "prosecutor" || msgs[1]["accepted"] != float64(6) || msgs[1]["rejected"] != float64(0) {
		t.Errorf("agent_message events = %v", msgs)
	}
	t.Run("the request holds the contract, the captured request and the candidate, and no holdout", func(t *testing.T) {
		c := fx.agents.callsOf("prosecutor")[0]
		f := fields(t, c)
		var contract string
		_ = json.Unmarshal(f["contract_yaml"], &contract)
		if contract != thingsContract {
			t.Error("contract_yaml must be the pinned contract text")
		}
		if !strings.Contains(string(f["captured_request"]), `"/api/things"`) || !strings.Contains(string(f["captured_request"]), `"n":0`) {
			t.Errorf("captured_request = %s", f["captured_request"])
		}
		var diff string
		_ = json.Unmarshal(f["candidate_diff"], &diff)
		if !strings.Contains(diff, "svc/handler.go") || !strings.Contains(diff, "-return n") || !strings.Contains(diff, "+"+goodReplace) {
			t.Errorf("candidate_diff = %q", diff)
		}
		if string(f["max_cases"]) != "8" {
			t.Errorf("max_cases = %s", f["max_cases"])
		}
		stored := fx.scalar(`SELECT tree_hash FROM patches WHERE attempt_number = 1`)
		if c.Candidate != stored || c.Candidate == "" {
			t.Errorf("candidate hash = %q, want the patch tree hash %q", c.Candidate, stored)
		}
		for _, leak := range []string{"intent of H1", "intent of H2", "intent of H3", `"n":-5`, `"n":101`, `"n":100`, "PT1", "PT2"} {
			if strings.Contains(string(js(c.Fields)), leak) {
				t.Errorf("the Prosecutor request contains %q (R8.4)", leak)
			}
		}
	})
}

func TestProsecute_ABadCaseIsStoredWithItsReasonAndTheRestStand(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Cases = func() []obj {
		cs := prosecutorSet()
		cs[2]["contract_rule"] = "no_such_rule"
		return cs
	}
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if got := fx.scalar(`SELECT reject_reason FROM prosecutor_tests WHERE case_id = 'P3'`); !strings.Contains(got, "no_such_rule") {
		t.Errorf("reject_reason = %q", got)
	}
	msgs := fx.events("agent_message")
	if msgs[1]["accepted"] != float64(5) || msgs[1]["rejected"] != float64(1) {
		t.Errorf("counts = %v", msgs[1])
	}
}

func TestProsecute_NeverCallsTheAgentTwiceForOneInvestigation(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET status = 'GENERATING_PATCH', version = version + 1 WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	fx.mustStage(StageProsecute)
	if n := len(fx.agents.callsOf("prosecutor")); n != 1 {
		t.Errorf("%d Prosecutor calls, want 1: the case set is frozen once (R3.7)", n)
	}
	if fx.status() != "VALIDATING" {
		t.Errorf("status = %s", fx.status())
	}
}

// ---- verify -------------------------------------------------------------------------------

func validateVerdictDocument(t *testing.T, doc []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(doc, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["scope"].(string); !ok {
		t.Error("the stored document has no scope (R6.15)")
	}
	if _, ok := m["certificate"].(map[string]any); !ok {
		t.Error("the stored document has no certificate (R6.15)")
	}
	sd, err := jsonschema.UnmarshalJSON(bytes.NewReader(repoFile(t, "contracts", "verdict.schema.json")))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	_ = c.AddResource("v.json", sd)
	s, err := c.Compile("v.json")
	if err != nil {
		t.Fatal(err)
	}
	// the whole stored document, scope and certificate included (DEC-046)
	inst, _ := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err := s.Validate(inst); err != nil {
		t.Errorf("the stored verdict document violates verdict.schema.json: %v", err)
	}
	return m
}

func TestVerify_ACorrectPatchIsProvenAndCompletes(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.mustStage(StageVerify)

	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "PROVEN" {
		t.Fatalf("verdict = %q; checks %s", got, fx.scalar(`SELECT checks_json FROM verdicts WHERE attempt_number = 1`))
	}
	if fx.status() != "COMPLETED" || len(fx.jobStages()) != 2 {
		t.Errorf("status %s, jobs %v: a PROVEN verdict completes and queues nothing", fx.status(), fx.jobStages())
	}
	row := func(col string) string {
		return fx.scalar(`SELECT ` + col + ` FROM investigations WHERE id = 'inv_1'`)
	}
	if row("candidate_verdict") != "PROVEN" || row("causal_confidence") != "EXPERIMENTALLY_SUPPORTED" || row("infrastructure_status") != "HEALTHY" {
		t.Errorf("investigation dimensions: %s %s %s", row("candidate_verdict"), row("causal_confidence"), row("infrastructure_status"))
	}
	if got := fx.scalar(`SELECT status FROM patches WHERE attempt_number = 1`); got != "VERIFIED" {
		t.Errorf("patch status = %q", got)
	}
	if got := fx.scalar(`SELECT name || '/' || version FROM verification_policies`); got != "full/v1" {
		t.Errorf("policy = %q", got)
	}
	doc := fx.scalar(`SELECT document FROM verdicts WHERE attempt_number = 1`)
	m := validateVerdictDocument(t, []byte(doc))
	var full map[string]any
	_ = json.Unmarshal([]byte(doc), &full)
	if s, _ := full["scope"].(string); !strings.HasPrefix(s, "PROVEN within stated scope") || !strings.Contains(s, "things-service") || !strings.Contains(s, "POST /api/things") {
		t.Errorf("scope = %q", s)
	}
	if hashes, _ := m["hashes"].(map[string]any); hashes["manifest_hash"] != fx.mHash {
		t.Errorf("manifest hash = %v, want %s", hashes["manifest_hash"], fx.mHash)
	}
	if got := fx.scalar(`SELECT test_set_hash FROM verdicts WHERE attempt_number = 1`); got != fx.scalar(`SELECT document->'hashes'->>'test_set_hash' FROM verdicts WHERE attempt_number = 1`) {
		t.Error("the verdict row and the document agree on the case-set hash")
	}

	// what the runner was asked to run
	if len(fx.runner.Reqs) != 1 {
		t.Fatalf("%d runner calls", len(fx.runner.Reqs))
	}
	req := fx.runner.Reqs[0]
	bySuite := map[judge.Suite]int{}
	for _, c := range req.Cases {
		bySuite[c.Suite]++
	}
	if bySuite[judge.SuiteReplay] != 1 || bySuite[judge.SuiteProtected] != 2 || bySuite[judge.SuiteAdversarial] != 6 || bySuite[judge.SuiteHoldout] != 3 {
		t.Errorf("cases by suite = %v", bySuite)
	}
	if req.Commit != baseCommit || !strings.Contains(string(req.Overlay["svc/handler.go"]), goodReplace) || req.Reg.Service != "things-service" {
		t.Errorf("run request = commit %q, service %q", req.Commit, req.Reg.Service)
	}
	for _, c := range req.Cases {
		if c.Suite == judge.SuiteReplay && (c.CaseID != "R0" || c.ContractRule != "") {
			t.Errorf("the replay case = %+v: the original failing scenario, with no rule claim", c)
		}
	}

	// events: one case_result per visible case, the holdouts only as counts
	results := fx.events("case_result")
	if len(results) != 10 {
		t.Errorf("%d case_result events, want 9 cases + 1 holdout summary", len(results))
	}
	for _, e := range results {
		if e["suite"] == "holdout" {
			if e["case_id"] != nil || e["total"] != float64(3) || e["passed"] != float64(3) {
				t.Errorf("the holdout event must carry counts only: %v", e)
			}
		}
	}
	if v := fx.events("verdict"); len(v) != 1 || v[0]["verdict"] != "PROVEN" {
		t.Errorf("verdict events = %v", v)
	}
}

func TestVerify_NothingAboutAHoldoutLeaksAnywhere(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = edits("BUGGY_HOLDOUT")
	fx.toVerify()
	fx.mustStage(StageVerify)
	fx.mustStage(StageDefense) // attempt 2 gets the feedback
	text := fx.allText()
	for _, leak := range []string{"intent of H1", "intent of H2", "intent of H3", `"n":-5`, `"n":101`, `"n":100`} {
		if strings.Contains(text, leak) {
			t.Errorf("a holdout detail %q reached the database or an agent call (R8.2, R8.5)", leak)
		}
	}
}

func TestVerify_AGuiltyVerdictWithAttemptsLeftQueuesADefenseWithSanitizedFeedback(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = edits("BUGGY_HOLDOUT")
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "GUILTY" {
		t.Fatalf("verdict = %q", got)
	}
	if fx.status() != "GENERATING_PATCH" {
		t.Errorf("status = %s, want GENERATING_PATCH", fx.status())
	}
	if got := fx.jobStages(); got[len(got)-1] != "defense" {
		t.Errorf("jobs = %v, want a new defense", got)
	}
	if got := fx.scalar(`SELECT document->>'scope' FROM verdicts WHERE attempt_number = 1`); strings.Contains(got, "within stated scope") {
		t.Errorf("a GUILTY verdict claims no scope: %q", got)
	}
	validateVerdictDocument(t, []byte(fx.scalar(`SELECT document FROM verdicts WHERE attempt_number = 1`)))
	fx.agents.Edits = func(int) []patch.Edit {
		return []patch.Edit{{Path: "svc/handler.go", Search: "return n * 0 // BUGGY_HOLDOUT", Replace: goodReplace}}
	}
	fx.mustStage(StageDefense)
	f := fields(t, fx.agents.callsOf("defense")[1])
	if string(f["feedback"]) != `["holdout failed"]` {
		t.Errorf("feedback = %s: a holdout failure is the single string (R8.2)", f["feedback"])
	}
}

func TestVerify_AGuiltyVerdictOnTheLastAttemptIsUnresolvedAndEveryVerdictIsKept(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = edits("BUGGY_ALL")
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET max_patch_attempts = 1 WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	fx.toVerify()
	fx.mustStage(StageVerify)
	if fx.status() != "UNRESOLVED" || fx.scalar(`SELECT count(*) FROM verdicts`) != "1" {
		t.Errorf("status %s, verdicts %s", fx.status(), fx.scalar(`SELECT count(*) FROM verdicts`))
	}
	if got := fx.jobStages(); len(got) != 2 {
		t.Errorf("jobs = %v: nothing is queued after the last attempt", got)
	}
}

func TestVerify_UnprovenCompletesAndIsNotRetried(t *testing.T) {
	fx := newFixture(t)
	fx.runner.Tweak = func(c judge.Case, rep int, o *replayengine.ScenarioOutcome) {
		if c.CaseID == "PT1" {
			o.Steps[0].Mocks = nil // the mock recorder produced nothing: the assertion cannot be judged
		}
	}
	fx.toVerify()
	fx.mustStage(StageVerify)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "UNPROVEN" {
		t.Fatalf("verdict = %q", got)
	}
	if fx.status() != "COMPLETED" || len(fx.jobStages()) != 2 {
		t.Errorf("status %s, jobs %v: UNPROVEN ends the loop, a new patch does not supply missing evidence", fx.status(), fx.jobStages())
	}
}

func TestVerify_AFileThatDoesNotMatchItsPinIsNotExecuted(t *testing.T) {
	tests := []struct {
		name       string
		file       string
		check      string
		runnerCall bool
	}{
		{"the holdouts", "things.holdout.json", "holdout_suite", true},
		{"the protected suite", "things.protected.json", "protected_suite", true},
		{"the contract", "things.contract.yaml", "business_contract", false},
		{"the fixture", "fixture.sql", "context_sufficient", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.toVerify()
			fx.write(tc.file, append(mustRead(t, fx.root, tc.file), []byte("\n# changed after the manifest was sealed\n")...))
			fx.mustStage(StageVerify)
			if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "UNPROVEN" {
				t.Fatalf("verdict = %q", got)
			}
			if got := fx.scalar(`SELECT document->'checks'->'` + tc.check + `'->>'state' FROM verdicts WHERE attempt_number = 1`); got != "ERROR" {
				t.Errorf("%s = %q, want ERROR (R5.10)", tc.check, got)
			}
			if tc.runnerCall && len(fx.runner.Reqs) != 1 {
				t.Errorf("%d runner calls", len(fx.runner.Reqs))
			}
			if !tc.runnerCall && len(fx.runner.Reqs) != 0 {
				t.Error("nothing may execute when the contract or the fixture is not the pinned one")
			}
			if tc.runnerCall {
				for _, c := range fx.runner.Reqs[0].Cases {
					if strings.Contains(tc.file, "holdout") && c.Suite == judge.SuiteHoldout || strings.Contains(tc.file, "protected") && c.Suite == judge.SuiteProtected {
						t.Errorf("a case of the changed file was run: %s", c.CaseID)
					}
				}
			}
		})
	}
}

func TestVerify_ARetriedJobIsDegradedButStillJudged(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	l := fx.lease(StageVerify)
	l.Attempts = 2
	if h, c := fx.stageWith(l); h != nil || c != nil {
		t.Fatal(h, c)
	}
	if got := fx.scalar(`SELECT infrastructure_status FROM investigations WHERE id = 'inv_1'`); got != "DEGRADED" {
		t.Errorf("infrastructure_status = %q", got)
	}
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "PROVEN" {
		t.Errorf("verdict = %q", got)
	}
}

func TestVerify_ATamperedPatchIsNeverRun(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	if _, err := fx.pool.Exec(context.Background(), `UPDATE patches SET tree_hash = 'sha256:`+strings.Repeat("0", 64)+`' WHERE attempt_number = 1`); err != nil {
		t.Fatal(err)
	}
	err, _ := fx.stage(StageVerify)
	if err == nil || !isPermanent(err) {
		t.Fatalf("error = %v, want a permanent failure", err)
	}
	if len(fx.runner.Reqs) != 0 {
		t.Error("nothing runs when the re-applied tree differs from the stored one")
	}
}

func TestVerify_NoCaseRunnerIsAPermanentFailure(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.cfg.Runner = nil
	fx.build()
	err, _ := fx.stage(StageVerify)
	if err == nil || !isPermanent(err) || !strings.Contains(err.Error(), "runner") {
		t.Errorf("error = %v", err)
	}
}

func TestVerify_InfrastructureErrorsAreRetriedAndNeverAVerdict(t *testing.T) {
	for _, base := range []error{sandbox.ErrInfra} {
		fx := newFixture(t)
		fx.toVerify()
		fx.runner.Err = fmt.Errorf("replay: %w", base)
		err, _ := fx.stage(StageVerify)
		if err == nil || isPermanent(err) || !errors.Is(err, base) {
			t.Fatalf("error = %v, want the infrastructure error, not permanent", err)
		}
		if fx.scalar(`SELECT count(*) FROM verdicts`) != "0" || fx.status() != "VALIDATING" {
			t.Error("an infrastructure error writes nothing")
		}
	}
}

func TestVerify_AnAdmissionStopIsABudgetStopWithNoVerdict(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.runner.Err = fmt.Errorf("run: %w", sandbox.ErrAdmission)
	fx.mustStage(StageVerify)
	if fx.status() != "UNRESOLVED" || fx.scalar(`SELECT count(*) FROM verdicts`) != "0" {
		t.Errorf("status %s: a budget stop is UNRESOLVED and implies no verdict for the interrupted attempt", fx.status())
	}
	if e := fx.events("error"); len(e) != 1 || e[0]["kind"] != "budget" {
		t.Errorf("error events = %v", e)
	}
	if got := fx.scalar(`SELECT status FROM patches WHERE attempt_number = 1`); got != "APPLIED" {
		t.Errorf("the patch is kept as it was: %q", got)
	}
}

// ---- failure paths ------------------------------------------------------------------------

func TestStages_AWrongStateIsAPermanentFailure(t *testing.T) {
	for _, stage := range []string{StageDefense, StageProsecute, StageVerify} {
		for _, status := range []string{"COMPLETED", "ANALYZING", "CANCELLING"} {
			fx := newFixture(t)
			if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET status = $1 WHERE id = 'inv_1'`, status); err != nil {
				t.Fatal(err)
			}
			if err, _ := fx.stage(stage); err == nil || !isPermanent(err) {
				t.Errorf("%s in %s: error = %v, want a permanent failure", stage, status, err)
			}
		}
	}
	fx := newFixture(t)
	if err, _ := fx.stage("nonsense"); err == nil || !isPermanent(err) {
		t.Errorf("an unknown stage must be permanent: %v", err)
	}
	t.Run("verify needs a patch and a frozen set", func(t *testing.T) {
		fx := newFixture(t)
		if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET status = 'VALIDATING' WHERE id = 'inv_1'`); err != nil {
			t.Fatal(err)
		}
		if err, _ := fx.stage(StageVerify); err == nil || !isPermanent(err) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestAgents_ErrorsAreClassified(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		permanent bool
	}{
		{"no recording for this exact request", &agentclient.ServiceError{Code: "RECORDED_RESPONSE_UNAVAILABLE"}, true},
		{"a response that violates the contract", fmt.Errorf("%w: x", agentclient.ErrInvalidResponse), true},
		{"a response that answers another request", agentclient.ErrWrongAnswer, true},
		{"schema invalid after the repair retry", &agentclient.ServiceError{Code: "SCHEMA_INVALID_AFTER_RETRY"}, true},
		{"a timeout", &agentclient.ServiceError{Code: "PROVIDER_TIMEOUT"}, false},
		{"rate limited", &agentclient.ServiceError{Code: "PROVIDER_RATE_LIMITED"}, false},
		{"a transport error", errors.New("connection reset"), false},
	}
	for _, role := range []string{"defense", "prosecutor"} {
		for _, tc := range tests {
			t.Run(role+": "+tc.name, func(t *testing.T) {
				fx := newFixture(t)
				if role == "prosecutor" {
					fx.mustStage(StageDefense)
				}
				fx.agents.Err = map[string]error{role: tc.err}
				stage := StageDefense
				if role == "prosecutor" {
					stage = StageProsecute
				}
				err, _ := fx.stage(stage)
				if err == nil || isPermanent(err) != tc.permanent {
					t.Errorf("error = %v, permanent = %v, want permanent = %v", err, isPermanent(err), tc.permanent)
				}
			})
		}
	}
}

func TestBudget_ADeadlineThatPassedIsABudgetStopWithNoCall(t *testing.T) {
	for _, stage := range []string{StageDefense, StageVerify} {
		fx := newFixture(t)
		if stage == StageVerify {
			fx.toVerify()
		}
		calls := len(fx.agents.Calls)
		fx.now = fx.now.Add(8 * time.Minute) // started_at is 10 s before fixedNow; the fixture's cap is 480 s (DEC-061)
		fx.mustStage(stage)
		if fx.status() != "UNRESOLVED" {
			t.Errorf("%s: status = %s, want UNRESOLVED", stage, fx.status())
		}
		if len(fx.agents.Calls) != calls || len(fx.runner.Reqs) != 0 {
			t.Errorf("%s: a stage past the deadline calls nothing", stage)
		}
		e := fx.events("error")
		if len(e) != 1 || e[0]["kind"] != "budget" || e[0]["resource"] != "investigation_deadline" {
			t.Errorf("%s: error events = %v", stage, e)
		}
	}
	t.Run("just inside the deadline the stage runs", func(t *testing.T) {
		fx := newFixture(t)
		fx.now = fx.now.Add(460 * time.Second)
		fx.mustStage(StageDefense)
		if fx.status() != "GENERATING_PATCH" || len(fx.agents.Calls) != 1 {
			t.Errorf("status %s, %d calls", fx.status(), len(fx.agents.Calls))
		}
	})
}

func TestCancel_ARaceMakesTheCompletionFailAndLeavesNothing(t *testing.T) {
	fx := newFixture(t)
	res, err := fx.deps.Handler()(context.Background(), fx.lease(StageDefense))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pool.Exec(context.Background(), `UPDATE investigations SET status = 'CANCELLING', version = version + 1 WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(context.Background(), fx.pool, func(tx pgx.Tx) error { return res.Write(context.Background(), tx) })
	if !errors.Is(err, investigation.ErrConflict) && !errors.Is(err, investigation.ErrIllegalTransition) {
		t.Fatalf("completion error = %v, want a conflict", err)
	}
	if fx.scalar(`SELECT count(*) FROM patches`) != "0" || len(fx.jobStages()) != 0 {
		t.Error("the discarded stage left rows behind (R6.10)")
	}
}
