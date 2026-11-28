package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestResults_TrialAndPatches_ServeWhatTheObserversStored(t *testing.T) {
	ts, id := queuedInvestigation(t)
	pool := poolFor(t, ts)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		 VALUES ('man_t', '` + id + `', 1, '{"database":{"fixture_ref":"f.sql","fixture_digest":"sha256:fixture"}}', 'sha256:` + strings.Repeat("a", 64) + `', 'APPROXIMATE', '{}')`,
		`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, commit_sha, outcome, resource_usage, created_at)
		 VALUES ('run_b', 'man_t', 'BASELINE', 'COMPLETED', 'c1', '{"steps":[{"id":"request","status":500,"transport":"response","latency_ms":9}],"duration_ms":1200,"db_changes":[],"mock_calls":{"counts":{"payment_gateway.charge":0},"ok":true},"match":{"status":"MATCHED"}}',
		         '{"OOMKilled":false,"ExitCode":0,"MemoryPeakBytes":1000,"PIDsPeak":7,"LogBytes":130}', now() - interval '3 minutes')`,
		`INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, reproduction_status)
		 VALUES ('rr_b', 'run_b', '{}', '{}', 'HTTP_500_RECOVERED', 'MATCHED')`,
		`INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, patch_hash, status, policy_violations, literal_warnings, provenance)
		 VALUES ('pat_1', '` + id + `', 1, 'c1', '[{"path":"payment/installment.go","search":"a","replace":"b"}]', 'sha256:tree', 'sha256:patch', 'VERIFIED', '[]', '["installments <= 0 compares a captured value"]', 'REPLAY')`,
		`INSERT INTO sandbox_runs (id, manifest_id, patch_id, run_type, status, commit_sha, outcome, resource_usage, created_at)
		 VALUES ('run_pt1', 'man_t', 'pat_1', 'CANDIDATE', 'COMPLETED', 'c1', '{"steps":[{"status":422,"transport":"response"}],"duration_ms":2100,"db_changes":[{"table":"accounts","key":"acc_1","kind":"updated","columns":[{"column":"balance","before":1000,"after":500}]}],"mock_calls":{"counts":{"payment_gateway.charge":1},"ok":true},"incomplete":false,"image":"tm-app:x","warm_clone":false}',
		         '{"OOMKilled":false,"ExitCode":0}', now() - interval '2 minutes')`,
		`INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures)
		 VALUES ('tex_pt1', 'run_pt1', 'protected', 'PT1', 1, 'HTTP_422', 'PASS', '[]')`,
		`INSERT INTO sandbox_runs (id, manifest_id, patch_id, run_type, status, commit_sha, outcome, resource_usage, created_at)
		 VALUES ('run_h1', 'man_t', 'pat_1', 'CANDIDATE', 'COMPLETED', 'c1', '{"steps":[{"status":500,"transport":"response"}],"duration_ms":1900,"mock_calls":{"counts":{},"ok":true},"incomplete":false}',
		         '{"OOMKilled":false,"ExitCode":0}', now() - interval '1 minute')`,
		`INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures)
		 VALUES ('tex_h1', 'run_h1', 'holdout', 'H1', 1, 'HTTP_500', 'FAIL', '[{"kind":"status"}]')`,
		`INSERT INTO prosecutor_tests (id, investigation_id, case_id, case_json, visibility, status, reject_reason, contract_rule)
		 VALUES ('pt_1', '` + id + `', 'P1', '{"case_id":"P1","intent":"negative installments are refused","steps":[{"request":{"method":"POST","path":"/api/payments","body":{"amount":31337}}}]}', 'visible', 'accepted', NULL, 'invalid_installments'),
		        ('pt_2', '` + id + `', 'P2', '{"case_id":"P2","intent":"one too many"}', 'visible', 'rejected', 'over_cap', 'valid_payment')`,
		`INSERT INTO hypotheses (id, investigation_id, hypothesis_key, description, observation, evidence_refs, experiment, status, rank, provenance)
		 VALUES ('hyp_1', '` + id + `', 'H1', 'installments is not validated', 'divide by zero', '["E001"]', '{"change":"0 -> 2","predicted_outcome":"no panic"}', 'EXPERIMENTALLY_SUPPORTED', 1, 'REPLAY')`,
		`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_t', 'full', '1', 'sha256:c', '[]')`,
		`INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		 VALUES ('ver_t', '` + id + `', 'pat_1', 1, 'GUILTY', 'pol_t', '{}', 'sha256:m', 'sha256:t',
		         '{"verdict":"GUILTY","literal_warnings":["installments <= 0 compares a captured value"],"counts":{"holdouts":{"total":7,"passed":6,"failed":1}}}')`,
		`UPDATE investigations SET candidate_verdict = 'GUILTY' WHERE id = '` + id + `'`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}

	t.Run("results", func(t *testing.T) {
		r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/results", adminToken, nil)
		runs, _ := r.body["runs"].([]any)
		if r.status != 200 || len(runs) != 3 {
			t.Fatalf("results = %d %v", r.status, r.body)
		}
		base := runs[0].(map[string]any)
		out, _ := base["outcome"].(map[string]any)
		if base["id"] != "run_b" || base["run_type"] != "BASELINE" || base["fixture_digest"] != "sha256:fixture" || base["duration_ms"] != float64(1200) ||
			out["outcome_class"] != "HTTP_500_RECOVERED" || out["reproduction_status"] != "MATCHED" || out["http_status"] != float64(500) {
			t.Errorf("baseline run = %v", base)
		}
		if ch, ok := base["db_changes"].([]any); !ok || len(ch) != 0 {
			t.Errorf("an observed no-change is an empty list: %v", base["db_changes"])
		}
		pt := runs[1].(map[string]any)
		ch, _ := pt["db_changes"].([]any)
		mc, _ := pt["mock_calls"].(map[string]any)
		ex, _ := pt["executions"].([]any)
		if pt["patch_id"] != "pat_1" || len(ch) != 1 || mc["ok"] != true || len(ex) != 1 {
			t.Fatalf("candidate run = %v", pt)
		}
		if c := ch[0].(map[string]any); c["table"] != "accounts" || c["kind"] != "updated" {
			t.Errorf("row change = %v", c)
		}
		if e := ex[0].(map[string]any); e["suite"] != "protected" || e["case_id"] != "PT1" || e["state"] != "PASS" || e["outcome_class"] != "HTTP_422" {
			t.Errorf("execution = %v", e)
		}
		ho := runs[2].(map[string]any)
		hx, _ := ho["executions"].([]any)
		if ho["db_changes"] != nil || len(hx) != 1 {
			t.Fatalf("holdout run = %v: no row changes (sealed, R8.5)", ho)
		}
		if e := hx[0].(map[string]any); e["suite"] != "holdout" || e["state"] != "FAIL" {
			t.Errorf("holdout execution = %v", e)
		} else if f, _ := e["failures"].([]any); len(f) != 1 || f[0] != "status" {
			t.Errorf("holdout failures = %v: the kind only", e["failures"])
		}
	})

	t.Run("trial", func(t *testing.T) {
		r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/trial", adminToken, nil)
		if r.status != 200 {
			t.Fatalf("trial = %d %v", r.status, r.body)
		}
		att, _ := r.body["attempts"].([]any)
		cases, _ := r.body["prosecutor_cases"].([]any)
		hyp, _ := r.body["hypotheses"].([]any)
		hold, _ := r.body["holdouts"].(map[string]any)
		if len(att) != 1 || len(cases) != 2 || len(hyp) != 1 || r.body["final_verdict"] != "GUILTY" {
			t.Fatalf("trial = %v", r.body)
		}
		a := att[0].(map[string]any)
		v, _ := a["verdict"].(map[string]any)
		if a["attempt_number"] != float64(1) || a["patch_id"] != "pat_1" || v["verdict"] != "GUILTY" {
			t.Errorf("attempt = %v", a)
		}
		if w, _ := v["literal_warnings"].([]any); len(w) != 1 {
			t.Errorf("the Judge document's literal warnings: %v", v)
		}
		p1, p2 := cases[0].(map[string]any), cases[1].(map[string]any)
		if p1["case_id"] != "P1" || p1["status"] != "accepted" || p1["intent"] != "negative installments are refused" || p1["contract_rule"] != "invalid_installments" {
			t.Errorf("P1 = %v", p1)
		}
		if p2["status"] != "rejected" || p2["reject_reason"] != "over_cap" {
			t.Errorf("P2 = %v", p2)
		}
		if hold["total"] != float64(7) || hold["passed"] != float64(6) || hold["failed"] != float64(1) {
			t.Errorf("holdouts = %v: counts only", hold)
		}
		if h := hyp[0].(map[string]any); h["id"] != "H1" || h["status"] != "EXPERIMENTALLY_SUPPORTED" {
			t.Errorf("hypothesis = %v", h)
		}
		raw, err := json.Marshal(r.body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "31337") {
			t.Error("the trial view lists cases, never their request inputs")
		}
	})

	t.Run("patches", func(t *testing.T) {
		r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/patches", adminToken, nil)
		items, _ := r.body["items"].([]any)
		if r.status != 200 || len(items) != 1 {
			t.Fatalf("patches = %d %v", r.status, r.body)
		}
		p := items[0].(map[string]any)
		ed, _ := p["edits"].([]any)
		lw, _ := p["literal_warnings"].([]any)
		if p["id"] != "pat_1" || p["status"] != "VERIFIED" || p["tree_hash"] != "sha256:tree" || p["provenance"] != "REPLAY" || len(ed) != 1 || len(lw) != 1 {
			t.Errorf("patch = %v", p)
		}
	})

	t.Run("an unknown investigation is 404 on all three", func(t *testing.T) {
		for _, p := range []string{"results", "trial", "patches"} {
			if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_nope/"+p, adminToken, nil); r.status != 404 {
				t.Errorf("%s = %d", p, r.status)
			}
		}
	})

	t.Run("an investigation with nothing yet is empty, not an error", func(t *testing.T) {
		ts2, fresh := queuedInvestigation(t)
		r := call(t, ts2, http.MethodGet, "/api/v1/investigations/"+fresh+"/results", adminToken, nil)
		if runs, ok := r.body["runs"].([]any); r.status != 200 || !ok || len(runs) != 0 {
			t.Errorf("results = %d %v", r.status, r.body)
		}
		r = call(t, ts2, http.MethodGet, "/api/v1/investigations/"+fresh+"/trial", adminToken, nil)
		if att, ok := r.body["attempts"].([]any); r.status != 200 || !ok || len(att) != 0 || r.body["final_verdict"] != "NOT_EVALUATED" {
			t.Errorf("trial = %d %v: no attempt, and the stored column's NOT_EVALUATED", r.status, r.body)
		}
	})
}
