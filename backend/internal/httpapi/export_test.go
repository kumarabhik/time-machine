package httpapi_test

// L01 (design §24.3, §28.7): GET /investigations/{id}/export?format=go serves the regression-test
// bundle. It refuses (409) when there is nothing valid to export: no reproduced baseline, no
// candidate that passed the original scenario, or a contract that no longer matches its pin.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/storage"
)

func exportable(t *testing.T, contractHash string) (*httptest.Server, func(string) string, func(string)) {
	t.Helper()
	srv, id := queuedInvestigation(t)
	pool := poolFor(t, srv)
	m := map[string]any{
		"scenario": map[string]any{"scenario_id": "s", "failing_step": "request", "steps": []any{map[string]any{"step_id": "request", "request": map[string]any{
			"method": "POST", "path": "/api/payments", "headers": map[string]string{"Content-Type": "application/json"},
			"body": map[string]any{"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 0},
		}}}},
		"database":     map[string]any{"fixture_ref": "demo/fixtures/payment-pre-state-v1.sql", "fixture_digest": "sha256:fixture"},
		"determinism":  map[string]any{"frozen_time": "2026-11-24T11:20:00Z", "rng_seed": 42},
		"dependencies": []any{map[string]any{"name": "payment_gateway", "mode": "strict_mock"}},
		"contract":     map[string]any{"route": "POST /api/payments", "contract_version": 1, "contract_hash": contractHash},
		"source":       map[string]any{"commit_sha": "f7f87e9402521c19d7f340bf946f9e32b740cef5"},
	}
	content, _ := json.Marshal(m)
	run := func(s string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), s, args...); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	run(`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_x', $1, 1, $2, 'sha256:`+strings.Repeat("a", 64)+`', 'APPROXIMATE', '{}')`, id, content)
	run(`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, commit_sha, outcome) VALUES ('run_b', 'man_x', 'BASELINE', 'COMPLETED', 'c1', '{}')`)
	run(`INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, reproduction_status)
		VALUES ('rr_b', 'run_b', '{}', '{}', 'HTTP_500_RECOVERED', 'MATCHED')`)
	run(`UPDATE investigations SET reproduction_status = 'MATCHED' WHERE id = $1`, id)
	run(`INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, patch_hash, status, policy_violations, literal_warnings, provenance)
		VALUES ('pat_2', $1, 2, 'c1', '[]', 'sha256:tree', 'sha256:patch2', 'VERIFIED', '[]', '[]', 'LIVE')`, id)
	run(`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_x', 'full', '1', 'sha256:c', '[]')`)
	run(`INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		VALUES ('ver_2', $1, 'pat_2', 2, 'UNPROVEN', 'pol_x', '{}', 'sha256:m', 'sha256:t', '{"verdict":"UNPROVEN"}')`, id)
	execs := func(state string) {
		for rep := 1; rep <= 3; rep++ {
			r := "run_r0_" + string(rune('0'+rep))
			run(`INSERT INTO sandbox_runs (id, manifest_id, patch_id, run_type, status, commit_sha, outcome) VALUES ($1, 'man_x', 'pat_2', 'CANDIDATE', 'COMPLETED', 'c1', '{}')`, r)
			run(`INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures, contract_rule)
				VALUES ($1, $2, 'replay', 'R0', $3, 'HTTP_422', $4, '[]', 'invalid_installments')`, "tex_"+r, r, rep, state)
		}
	}
	return srv, func(format string) string { return "/api/v1/investigations/" + id + "/export?format=" + format }, execs
}

func realContractHash(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "business", "payments-create.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return storage.Digest(b)
}

func TestExport_ServesTheGoBundleForAValidatedScenario(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	r := call(t, srv, http.MethodGet, url("go"), adminToken, nil)
	if r.status != 200 || r.body["format"] != "go" {
		t.Fatalf("export = %d %v", r.status, r.body)
	}
	files, _ := r.body["files"].([]any)
	var scenario string
	for _, f := range files {
		m := f.(map[string]any)
		if strings.HasSuffix(m["path"].(string), ".scenario.json") {
			scenario = m["content"].(string)
		}
	}
	for _, want := range []string{`"invalid_installments"`, `400`, `422`, `"INVALID_INSTALLMENTS"`, `\"installments\": 0`} {
		if !strings.Contains(scenario, want) {
			t.Errorf("scenario lacks %s:\n%s", want, scenario)
		}
	}
	as, _ := r.body["assumptions"].([]any)
	joined := ""
	for _, a := range as {
		joined += a.(string) + "\n"
	}
	for _, want := range []string{"demo/fixtures/payment-pre-state-v1.sql", "FROZEN_TIME=2026-11-24T11:20:00Z", "RNG_SEED=42", "payment_gateway",
		"HTTP_500_RECOVERED", "attempt 2", "UNPROVEN", "3 of 3"} {
		if !strings.Contains(joined, want) {
			t.Errorf("assumptions lack %q:\n%s", want, joined)
		}
	}
}

func TestExport_RefusesWhatIsNotValidToExport(t *testing.T) {
	t.Run("no candidate passed the original scenario", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("FAIL")
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d %v, want 409", r.status, r.body)
		}
	})
	t.Run("no candidate ran at all", func(t *testing.T) {
		srv, url, _ := exportable(t, realContractHash(t))
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d %v, want 409", r.status, r.body)
		}
	})
	t.Run("the contract does not match its pin", func(t *testing.T) {
		srv, url, execs := exportable(t, "sha256:"+strings.Repeat("0", 64))
		execs("PASS")
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 || !strings.Contains(r.body["message"].(string), "pin") {
			t.Errorf("export = %d %v, want 409 naming the pin", r.status, r.body)
		}
	})
	t.Run("the baseline did not reproduce", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("PASS")
		pool := poolFor(t, srv)
		if _, err := pool.Exec(context.Background(), `UPDATE investigations SET reproduction_status = 'AMBIGUOUS'`); err != nil {
			t.Fatal(err)
		}
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d %v, want 409", r.status, r.body)
		}
	})
	t.Run("an unknown investigation", func(t *testing.T) {
		srv, _, _ := exportable(t, realContractHash(t))
		if r := call(t, srv, http.MethodGet, "/api/v1/investigations/inv_nope/export?format=go", adminToken, nil); r.status != 404 {
			t.Errorf("export = %d, want 404", r.status)
		}
	})
	t.Run("a format that is not offered", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("PASS")
		if r := call(t, srv, http.MethodGet, url("pytest"), adminToken, nil); r.status != 400 {
			t.Errorf("export = %d, want 400", r.status)
		}
	})
}
