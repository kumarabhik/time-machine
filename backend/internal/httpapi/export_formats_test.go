package httpapi_test

// P2-07 (design §28.7): format=pytest, jest and gtest export the same validated scenario as
// format=go (L01), but only for a PROVEN verdict and only with every evidence digest present.
// format=go is unchanged.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var newExportFormats = []string{"pytest", "jest", "gtest"}

// relabelProven makes the exportable fixture's verdict PROVEN. Verdict rows are immutable by
// trigger, and the shared fixture stores UNPROVEN, so the trigger is lifted only in this test's own
// throwaway database, only for this one arranging statement.
func relabelProven(t *testing.T, srv interface{ Close() }, run func(string)) {
	t.Helper()
	run(`ALTER TABLE verdicts DISABLE TRIGGER verdicts_immutable`)
	run(`UPDATE verdicts SET verdict = 'PROVEN', document = '{"verdict":"PROVEN"}' WHERE id = 'ver_2'`)
	run(`ALTER TABLE verdicts ENABLE TRIGGER verdicts_immutable`)
}

func scenarioOf(t *testing.T, body map[string]any) string {
	t.Helper()
	files, _ := body["files"].([]any)
	for _, f := range files {
		m := f.(map[string]any)
		if strings.HasSuffix(m["path"].(string), ".scenario.json") {
			return m["content"].(string)
		}
	}
	return ""
}

func TestExportFormats_ServesEachFormatForAProvenVerdict(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	relabelProven(t, srv, func(s string) {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	})
	g := call(t, srv, http.MethodGet, url("go"), adminToken, nil)
	if g.status != 200 {
		t.Fatalf("go = %d %v", g.status, g.body)
	}
	want := scenarioOf(t, g.body)
	for _, f := range newExportFormats {
		r := call(t, srv, http.MethodGet, url(f), adminToken, nil)
		if r.status != 200 || r.body["format"] != f {
			t.Fatalf("%s = %d %v", f, r.status, r.body)
		}
		if got := scenarioOf(t, r.body); got == "" || got != want {
			t.Errorf("%s scenario differs from the go export's", f)
		}
		if text := bundleText(t, r.body); !strings.Contains(text, "PROVEN") || !strings.Contains(text, "sha256:patch2") {
			t.Errorf("%s bundle does not name the PROVEN verdict and its patch", f)
		}
	}
}

// Fail closed: a validated scenario whose verdict is not PROVEN exports only as go (L01 unchanged).
func TestExportFormats_RefuseANonProvenVerdict(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t)) // the fixture's verdict is UNPROVEN
	execs("PASS")
	if r := call(t, srv, http.MethodGet, url("go"), adminToken, nil); r.status != 200 {
		t.Fatalf("go = %d %v, want L01 unchanged", r.status, r.body)
	}
	for _, f := range newExportFormats {
		r := call(t, srv, http.MethodGet, url(f), adminToken, nil)
		if r.status != 409 || r.code() != "NOT_PROVEN" || r.body["files"] != nil {
			t.Errorf("%s = %d %v, want 409 NOT_PROVEN", f, r.status, r.body)
		}
	}
}

func TestExportFormats_RefuseAMissingEvidenceDigest(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	run := func(s string) {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	relabelProven(t, srv, run)
	run(`UPDATE patches SET patch_hash = NULL WHERE id = 'pat_2'`)
	for _, f := range newExportFormats {
		r := call(t, srv, http.MethodGet, url(f), adminToken, nil)
		if r.status != 409 || r.code() != "MISSING_EVIDENCE" {
			t.Errorf("%s without a patch digest = %d %v, want 409 MISSING_EVIDENCE", f, r.status, r.body)
		}
	}
}

func TestExportFormats_AnUnknownFormatIsRefused(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	for _, f := range []string{"java", "GO", "pytest%20", "..%2Fgo"} {
		if r := call(t, srv, http.MethodGet, url(f), adminToken, nil); r.status != 400 {
			t.Errorf("format %q = %d %v, want 400", f, r.status, r.body)
		}
	}
}

// Another project's investigation is 404 in every format, never a bundle.
func TestExportFormats_AnotherProjectsInvestigationIsNotFound(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	run := func(s string) {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	relabelProven(t, srv, run)
	run(`INSERT INTO projects (id, name) VALUES ('prj_other', 'other')`)
	run(`UPDATE incidents SET project_id = 'prj_other'`)
	for _, f := range newExportFormats {
		r := call(t, srv, http.MethodGet, url(f), adminToken, nil)
		if r.status != 404 || strings.Contains(bundleText(t, r.body), "installments") {
			t.Errorf("%s of another project's investigation = %d, want 404 and no content", f, r.status)
		}
	}
}

// Nothing sealed reaches any bundle: no holdout request, case ID or intent (AGENTS.md Rule 5.5).
func TestExportFormats_CarryNothingSealed(t *testing.T) {
	srv, url, execs := exportable(t, realContractHash(t))
	execs("PASS")
	pool := poolFor(t, srv)
	run := func(s string) {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	relabelProven(t, srv, run)
	run(`INSERT INTO sandbox_runs (id, manifest_id, patch_id, run_type, status, commit_sha, outcome) VALUES ('run_h1', 'man_x', 'pat_2', 'CANDIDATE', 'COMPLETED', 'c1', '{}')`)
	run(`INSERT INTO test_executions (id, run_id, suite, case_id, repeat_no, outcome_class, state, failures) VALUES ('tex_h1', 'run_h1', 'holdout', 'H1', 1, 'HTTP_422', 'PASS', '[]')`)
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
		t.Fatalf("holdouts: %v", err)
	}
	for _, f := range newExportFormats {
		r := call(t, srv, http.MethodGet, url(f), adminToken, nil)
		if r.status != 200 {
			t.Fatalf("%s = %d %v", f, r.status, r.body)
		}
		text := strings.ReplaceAll(bundleText(t, r.body), " ", "")
		for _, c := range suite.Cases {
			if strings.Contains(text, strings.ReplaceAll(c.Intent, " ", "")) || strings.Contains(text, `"`+c.CaseID+`"`) {
				t.Errorf("%s bundle names holdout %s", f, c.CaseID)
			}
			for _, s := range c.Steps {
				var v any
				if json.Unmarshal(s.Request.Body, &v) != nil {
					continue
				}
				compact, _ := json.Marshal(v)
				if len(compact) > 2 && strings.Contains(text, strings.ReplaceAll(string(compact), " ", "")) {
					t.Errorf("%s bundle contains holdout %s's request body", f, c.CaseID)
				}
			}
		}
	}
}
