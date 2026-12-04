package httpapi_test

// P2-09 (design A28.4): POST and GET /investigations/{id}/mutation-runs.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/mutation"
	"timemachine/backend/internal/project"
)

func mutationPath(id string) string { return "/api/v1/investigations/" + id + "/mutation-runs" }

func mutationAPI(t *testing.T, svc bool) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	cfg := guestDefaults()
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Demo = &demo.Service{Pool: s.Investigations.Pool, Config: *cfg}
		s.LLMMode = cfg.Mode
		if svc {
			s.MutationRuns = &mutation.Service{Pool: s.Investigations.Pool}
		}
	})
	pool := poolFor(t, ts)
	ctx := context.Background()
	if err := project.Bootstrap(ctx, pool, project.Config{AdminToken: adminToken, IngestToken: ingestToken, GuestToken: guestToken}, nil); err != nil {
		t.Fatal(err)
	}
	sha := demoCommits(t)
	for _, id := range []string{"inv_proven", "inv_guilty", "inv_noverdict"} {
		seedBisectable(t, pool, id, "COMPLETED", "MATCHED", sha["c3"])
	}
	seedVerdict(t, pool, "inv_proven", "PROVEN")
	seedVerdict(t, pool, "inv_guilty", "GUILTY")
	for _, id := range []string{"inv_proven", "inv_guilty"} {
		if _, err := pool.Exec(ctx, `INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, status, provenance)
			VALUES ('pat_`+id+`', '`+id+`', 1, 'abc', '[]', 'VERIFIED', 'REPLAY')`); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_view', 'v@x.test', 'V', 'viewer'), ('usr_dev', 'd@x.test', 'D', 'viewer'), ('usr_b', 'b@x.test', 'B', 'admin')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_view', 'viewer'), ('org_default', 'usr_dev', 'developer')`,
		`INSERT INTO organizations (id, name) VALUES ('org_b', 'b')`,
		`INSERT INTO projects (id, name, organization_id) VALUES ('prj_b', 'project b', 'org_b')`,
		`INSERT INTO memberships (organization_id, user_id, role, can_create_pr) VALUES ('org_b', 'usr_b', 'admin', true)`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_view', 'prj_demo', 'usr_view', 'admin', '` + auth.HashToken("tok-view") + `'),
			('t_dev', 'prj_demo', 'usr_dev', 'admin', '` + auth.HashToken("tok-dev") + `'),
			('t_b', 'prj_b', 'usr_b', 'admin', '` + auth.HashToken("tok-org-b") + `')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	return ts, pool
}

func TestMutationRuns_WhoMayAskAndWhoMayRead(t *testing.T) {
	ts, pool := mutationAPI(t, true)
	body := []byte(`{"max_mutants":3}`)
	guest := newBrowser(t, ts, guestToken)
	guest.do(http.MethodGet, "/api/v1/demo/status", "", "")
	for _, tc := range []struct {
		name, token string
		post, get   int
	}{
		{"no token", "", 401, 401},
		{"ingest token", ingestToken, 401, 401},
		{"viewer", "tok-view", 403, 200},
		{"admin of another organization", "tok-org-b", 404, 404},
	} {
		if r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), tc.token, body); r.status != tc.post {
			t.Errorf("%s: post = %d %v, want %d", tc.name, r.status, r.body, tc.post)
		}
		if r := call(t, ts, http.MethodGet, mutationPath("inv_proven"), tc.token, nil); r.status != tc.get {
			t.Errorf("%s: get = %d %v, want %d", tc.name, r.status, r.body, tc.get)
		}
	}
	if r := guest.do(http.MethodPost, mutationPath("inv_proven"), "", string(body)); r.status != 403 || r.body["code"] != "NOT_YOUR_INVESTIGATION" {
		t.Errorf("a guest on an investigation it did not start: %d %v", r.status, r.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM mutation_runs`) + countRows(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'mutation_test'`); n != 0 {
		t.Fatalf("refused callers wrote %d rows", n)
	}
	r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), "tok-dev", body)
	if r.status != http.StatusAccepted || r.body["status"] != "RUNNING" || r.body["max_mutants"] != float64(3) || r.body["verdict_id"] != "vrd_inv_proven" ||
		r.body["patch_id"] != "pat_inv_proven" || r.body["mutants"] != nil || r.body["summary"] != nil {
		t.Fatalf("a developer's request: %d %v", r.status, r.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'mutation_test' AND status = 'QUEUED'`); n != 1 {
		t.Errorf("%d queued jobs", n)
	}
}

func TestMutationRuns_RefusalsAndBounds(t *testing.T) {
	ts, pool := mutationAPI(t, true)
	for _, tc := range []struct {
		name, inv, body string
		want            int
		code            string
	}{
		{"not PROVEN", "inv_guilty", `{}`, 409, "NOT_PROVEN"},
		{"no verdict", "inv_noverdict", `{}`, 409, "NOT_PROVEN"},
		{"unknown investigation", "inv_nope", `{}`, 404, ""},
		{"zero mutants", "inv_proven", `{"max_mutants":0}`, 422, "VALIDATION_FAILED"},
		{"negative", "inv_proven", `{"max_mutants":-1}`, 422, "VALIDATION_FAILED"},
		{"above the cap", "inv_proven", `{"max_mutants":7}`, 422, "VALIDATION_FAILED"},
		{"not a number", "inv_proven", `{"max_mutants":"6"}`, 422, "VALIDATION_FAILED"},
		{"unknown field", "inv_proven", `{"mutants":6}`, 422, "VALIDATION_FAILED"},
	} {
		r := call(t, ts, http.MethodPost, mutationPath(tc.inv), adminToken, []byte(tc.body))
		if r.status != tc.want || (tc.code != "" && r.code() != tc.code) {
			t.Errorf("%s: %d %v, want %d %s", tc.name, r.status, r.body, tc.want, tc.code)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM mutation_runs`); n != 0 {
		t.Fatalf("refused requests wrote %d runs", n)
	}
	if r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), adminToken, []byte(`{"max_mutants":6}`)); r.status != 202 || r.body["max_mutants"] != float64(6) {
		t.Fatalf("the cap itself: %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), adminToken, nil); r.status != 409 || r.code() != "MUTATION_RUNNING" {
		t.Errorf("a second run while one runs: %d %v", r.status, r.body)
	}
}

func TestMutationRuns_AFinishedReportIsReadBackAsStored(t *testing.T) {
	ts, pool := mutationAPI(t, true)
	r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), adminToken, nil)
	if r.status != 202 {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	id := r.body["run_id"].(string)
	ms := []mutation.MutantResult{
		{ID: "M1", Path: "svc/handler.go", Line: 5, Operator: "BOUNDARY", Original: "<", Replacement: "<=", Outcome: mutation.OutcomeKilled, KilledBy: []string{"adversarial"}, FailedCases: []string{"P2"}},
		{ID: "M2", Path: "svc/handler.go", Line: 8, Operator: "ARITHMETIC", Original: "+", Replacement: "-", Outcome: mutation.OutcomeSurvived, KilledBy: []string{}, FailedCases: []string{}},
	}
	raw, err := json.Marshal(mutation.Result{Baseline: mutation.BaselinePassed, Mutants: ms, Summary: mutation.Summarize(true, ms)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE mutation_runs SET status = 'COMPLETED', result = $2, completed_at = now() WHERE id = $1`, id, raw); err != nil {
		t.Fatal(err)
	}
	list := call(t, ts, http.MethodGet, mutationPath("inv_proven"), "tok-view", nil)
	items, _ := list.body["items"].([]any)
	if list.status != 200 || len(items) != 1 {
		t.Fatalf("list: %d %v", list.status, list.body)
	}
	run := items[0].(map[string]any)
	sum, _ := run["summary"].(map[string]any)
	rate, _ := sum["rate"].(map[string]any)
	mutants, _ := run["mutants"].([]any)
	if run["status"] != "COMPLETED" || run["baseline"] != "PASSED" || len(mutants) != 2 || sum["killed"] != float64(1) || sum["survived"] != float64(1) ||
		sum["killed_only_by_prosecutor"] != float64(1) || rate["killed"] != float64(1) || rate["evaluated"] != float64(2) || rate["method"] != "clopper-pearson" ||
		run["completed_at"] == nil {
		t.Fatalf("report: %v", run)
	}
	if m := mutants[0].(map[string]any); m["outcome"] != "KILLED" || m["killed_by"].([]any)[0] != "adversarial" || m["operator"] != "BOUNDARY" {
		t.Errorf("mutant: %v", m)
	}
	// the verdict is exactly what it was
	if n := countRows(t, pool, `SELECT count(*) FROM verdicts WHERE investigation_id = 'inv_proven' AND verdict = 'PROVEN'`); n != 1 {
		t.Errorf("verdict rows %d", n)
	}
}

func TestMutationRuns_WithoutAServiceTheEndpointsAnswer501(t *testing.T) {
	ts, _ := mutationAPI(t, false)
	if r := call(t, ts, http.MethodPost, mutationPath("inv_proven"), adminToken, nil); r.status != 501 {
		t.Errorf("post: %d", r.status)
	}
	if r := call(t, ts, http.MethodGet, mutationPath("inv_proven"), adminToken, nil); r.status != 501 {
		t.Errorf("get: %d", r.status)
	}
}
