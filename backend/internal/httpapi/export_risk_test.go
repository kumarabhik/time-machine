package httpapi_test

// Edge-case audit (docs/EDGE_CASE_AUDIT.md) X1 and X2, plus X4 to X6 and X9.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bundleText(t *testing.T, body map[string]any) string {
	t.Helper()
	var b strings.Builder
	files, _ := body["files"].([]any)
	for _, f := range files {
		m := f.(map[string]any)
		b.WriteString(m["path"].(string) + "\n" + m["content"].(string) + "\n")
	}
	as, _ := body["assumptions"].([]any)
	for _, a := range as {
		b.WriteString(a.(string) + "\n")
	}
	return b.String()
}

// X1: an investigation of another project is 404, never its bundle.
func TestExport_AnotherProjectsInvestigationIsNotFound(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	if _, err := pool.Exec(context.Background(), `INSERT INTO projects (id, name) VALUES ('prj_other', 'other')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE incidents SET project_id = 'prj_other'`); err != nil {
		t.Fatal(err)
	}
	r := call(t, srv, http.MethodGet, url("go"), adminToken, nil)
	if r.status != 404 {
		t.Fatalf("export of another project's investigation = %d %v, want 404", r.status, r.body)
	}
	if strings.Contains(bundleText(t, r.body), "installments") {
		t.Error("a 404 carried bundle content")
	}
}

// X2: nothing sealed reaches the bundle: no holdout request, case ID or intent (R8.5).
func TestExport_TheBundleCarriesNothingSealed(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	// holdout executions of the same attempt, as the trial stores them (no rule, kinds only)
	if _, err := pool.Exec(context.Background(), `INSERT INTO sandbox_runs (id, manifest_id, patch_id, run_type, status, commit_sha, outcome)
		VALUES ('run_h1', 'man_x', 'pat_2', 'CANDIDATE', 'COMPLETED', 'c1', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures)
		VALUES ('tex_h1', 'run_h1', 'holdout', 'H1', 1, 'HTTP_422', 'PASS', '[]')`); err != nil {
		t.Fatal(err)
	}
	r := call(t, srv, http.MethodGet, url("go"), adminToken, nil)
	if r.status != 200 {
		t.Fatalf("export = %d %v", r.status, r.body)
	}
	text := bundleText(t, r.body)
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "demo", "holdouts", "payments-create.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			CaseID string `json:"case_id"`
			Intent string `json:"intent"`
			Steps  []struct {
				Request struct {
					Body json.RawMessage `json:"body"`
				} `json:"request"`
			} `json:"steps"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil || len(suite.Cases) == 0 {
		t.Fatalf("holdouts: %v (%d cases)", err, len(suite.Cases))
	}
	for _, c := range suite.Cases {
		if strings.Contains(text, c.Intent) {
			t.Errorf("the bundle contains holdout %s's intent", c.CaseID)
		}
		if strings.Contains(text, `"`+c.CaseID+`"`) || strings.Contains(text, " "+c.CaseID+" ") {
			t.Errorf("the bundle names holdout case %s", c.CaseID)
		}
		for _, s := range c.Steps {
			var v any
			if json.Unmarshal(s.Request.Body, &v) != nil {
				continue
			}
			compact, _ := json.Marshal(v)
			if len(compact) > 2 && strings.Contains(strings.ReplaceAll(text, " ", ""), strings.ReplaceAll(string(compact), " ", "")) {
				t.Errorf("the bundle contains holdout %s's request body", c.CaseID)
			}
		}
	}
}

// X4, X5: a scenario that passed only some repeats, or under different rules, is not validated.
func TestExport_APartialOrSplitPassIsNotValidated(t *testing.T) {
	t.Run("2 of 3 repeats passed", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("PASS")
		pool := poolFor(t, srv)
		if _, err := pool.Exec(context.Background(), `UPDATE test_executions SET state = 'FAIL' WHERE case_id = 'R0' AND repeat_no = 2`); err != nil {
			t.Fatal(err)
		}
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d, want 409", r.status)
		}
	})
	t.Run("the repeats name different rules", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("PASS")
		pool := poolFor(t, srv)
		if _, err := pool.Exec(context.Background(), `UPDATE test_executions SET contract_rule = 'invalid_amount' WHERE case_id = 'R0' AND repeat_no = 3`); err != nil {
			t.Fatal(err)
		}
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d, want 409", r.status)
		}
	})
	t.Run("a repeat names no rule", func(t *testing.T) {
		srv, url, execs := exportable(t, realContractHash(t))
		execs("PASS")
		pool := poolFor(t, srv)
		if _, err := pool.Exec(context.Background(), `UPDATE test_executions SET contract_rule = NULL WHERE case_id = 'R0' AND repeat_no = 1`); err != nil {
			t.Fatal(err)
		}
		if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 409 {
			t.Errorf("export = %d, want 409", r.status)
		}
	})
}

// X9: the format is required.
func TestExport_TheFormatIsRequired(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	missing := strings.TrimSuffix(url(""), "?format=")
	if r := call(t, srv, http.MethodGet, missing, adminToken, nil); r.status != 400 {
		t.Errorf("export without a format = %d, want 400", r.status)
	}
}
