package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/bisect"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
)

func demoCommits(t *testing.T) map[string]string {
	t.Helper()
	root, _ := filepath.Abs("../../..")
	b, err := os.ReadFile(filepath.Join(root, "var", "repos", "payment-service.commits.json"))
	if err != nil {
		t.Skipf("demo history missing (scripts/build_demo_history.py): %v", err)
	}
	var c map[string]struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range c {
		out[k] = v.SHA
	}
	return out
}

// seedBisectable adds a finished investigation of the demo project whose manifest names commit bad.
func seedBisectable(t *testing.T, pool *pgxpool.Pool, id, status, repro, bad string) {
	t.Helper()
	ctx := context.Background()
	var svc string
	if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE project_id = $1 AND name = 'payment-service'`, project.ProjectID).Scan(&svc); err != nil {
		t.Fatal(err)
	}
	var m manifest.Manifest
	m.Source.CommitSHA = bad
	b, _ := json.Marshal(m)
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, $2, $3, 'p', $1, 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
			[]any{"evt_" + id, project.ProjectID, svc}},
		{`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
			VALUES ($1, $2, $3, 'production', $1, 1, 'e', 'high', now(), now())`, []any{"inc_" + id, project.ProjectID, svc}},
		{`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash, status, reproduction_status)
			VALUES ($1, $2, 'usr_admin', 'reproduce_only', 'replay', $3, 'v1', $1, 'h', $4, $5)`, []any{id, "inc_" + id, "evt_" + id, status, repro}},
		{`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
			VALUES ($1, $2, 1, $3, $4, 'APPROXIMATE', '{}')`, []any{"man_" + id, id, b, storage.Digest(b)}},
	} {
		if _, err := pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("%s: %v", s.sql[:40], err)
		}
	}
}

func bisectPath(id string) string { return "/api/v1/investigations/" + id + "/bisect" }

func TestBisect_HTTP(t *testing.T) {
	sha := demoCommits(t)
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Bisects = &bisect.Service{Pool: s.Deployments.Pool, RepoRoot: s.RepoRoot, Regs: s.Regs}
	})
	pool := poolFor(t, ts)
	seedBisectable(t, pool, "inv_done", "COMPLETED", "MATCHED", sha["c3"])
	seedBisectable(t, pool, "inv_busy", "ANALYZING", "MATCHED", sha["c3"])
	seedBisectable(t, pool, "inv_nomatch", "COMPLETED", "MISMATCHED", sha["c3"])
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_view', 'v@x.test', 'V', 'viewer')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_view', 'viewer')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES ('t_view', 'prj_demo', 'usr_view', 'admin', '` + auth.HashToken("tok-view") + `')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	good := `{"good_commit":"` + sha["c0"] + `"}`

	for _, tc := range []struct {
		name, method, id, token, body string
		status                        int
		code                          string
	}{
		{"no token", http.MethodPost, "inv_done", "", good, 401, "UNAUTHORIZED"},
		{"ingest token", http.MethodPost, "inv_done", ingestToken, good, 401, "UNAUTHORIZED"},
		{"a viewer cannot start one", http.MethodPost, "inv_done", "tok-view", good, 403, "FORBIDDEN"},
		{"repeats 0", http.MethodPost, "inv_done", adminToken, `{"repeats":0}`, 422, "VALIDATION_FAILED"},
		{"repeats -1", http.MethodPost, "inv_done", adminToken, `{"repeats":-1}`, 422, "VALIDATION_FAILED"},
		{"repeats 4", http.MethodPost, "inv_done", adminToken, `{"repeats":4}`, 422, "VALIDATION_FAILED"},
		{"repeats not an integer", http.MethodPost, "inv_done", adminToken, `{"repeats":1.5}`, 422, "VALIDATION_FAILED"},
		{"short good commit", http.MethodPost, "inv_done", adminToken, `{"good_commit":"08aef5cc"}`, 422, "VALIDATION_FAILED"},
		{"unknown field", http.MethodPost, "inv_done", adminToken, `{"bad_commit":"` + sha["c1"] + `"}`, 422, "VALIDATION_FAILED"},
		{"not JSON", http.MethodPost, "inv_done", adminToken, `{`, 400, "MALFORMED_JSON"},
		{"unknown investigation", http.MethodPost, "inv_nope", adminToken, good, 404, "NOT_FOUND"},
		{"still running", http.MethodPost, "inv_busy", adminToken, good, 409, "INVESTIGATION_ACTIVE"},
		{"baseline not matched", http.MethodPost, "inv_nomatch", adminToken, good, 409, "BASELINE_NOT_MATCHED"},
		{"no good commit and no J07 pass", http.MethodPost, "inv_done", adminToken, `{}`, 422, "GOOD_COMMIT_REQUIRED"},
		{"good commit newer than the incident", http.MethodPost, "inv_done", adminToken, `{"good_commit":"` + sha["c3"] + `"}`, 422, "GOOD_COMMIT_NOT_ON_HISTORY"},
		{"good commit unknown", http.MethodPost, "inv_done", adminToken, `{"good_commit":"` + strings.Repeat("a", 40) + `"}`, 422, "GOOD_COMMIT_NOT_ON_HISTORY"},
		{"nothing to read yet", http.MethodGet, "inv_done", adminToken, "", 404, "NOT_FOUND"},
		{"a viewer reads", http.MethodGet, "inv_done", "tok-view", "", 404, "NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			r := call(t, ts, tc.method, bisectPath(tc.id), tc.token, body)
			if r.status != tc.status || r.code() != tc.code {
				t.Fatalf("got %d %v, want %d %s", r.status, r.body, tc.status, tc.code)
			}
		})
	}
	if n := countRows(t, pool, `SELECT count(*) FROM bisects`) + countRows(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'bisect'`); n != 0 {
		t.Fatalf("refused requests wrote %d rows", n)
	}

	r := call(t, ts, http.MethodPost, bisectPath("inv_done"), adminToken, []byte(`{"good_commit":"`+sha["c0"]+`","repeats":3}`))
	if r.status != 202 || r.body["status"] != "RUNNING" || r.body["range_size"] != float64(4) || r.body["repeats"] != float64(3) ||
		r.body["good_commit"] != sha["c0"] || r.body["bad_commit"] != sha["c3"] || len(r.body["steps"].([]any)) != 0 || len(r.body["assumptions"].([]any)) == 0 {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	if again := call(t, ts, http.MethodPost, bisectPath("inv_done"), adminToken, []byte(good)); again.status != 409 || again.code() != "BISECT_EXISTS" {
		t.Fatalf("second start = %d %v", again.status, again.body)
	}
	got := call(t, ts, http.MethodGet, bisectPath("inv_done"), "tok-view", nil)
	if got.status != 200 || got.body["bisect_id"] != r.body["bisect_id"] {
		t.Fatalf("read = %d %v", got.status, got.body)
	}
}

func TestBisect_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	if r := call(t, ts, http.MethodGet, bisectPath("inv_x"), adminToken, nil); r.status != 501 {
		t.Fatalf("get = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodPost, bisectPath("inv_x"), adminToken, []byte(`{}`)); r.status != 501 {
		t.Fatalf("post = %d %v", r.status, r.body)
	}
}

// A guest may bisect only an investigation its own session started.
func TestBisect_GuestOnlyItsOwnInvestigation(t *testing.T) {
	sha := demoCommits(t)
	cfg := guestDefaults()
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Demo = &demo.Service{Pool: s.Investigations.Pool, Config: *cfg}
		s.LLMMode = cfg.Mode
		s.Bisects = &bisect.Service{Pool: s.Deployments.Pool, RepoRoot: s.RepoRoot, Regs: s.Regs}
	})
	pool := poolFor(t, ts)
	if err := project.Bootstrap(context.Background(), pool, project.Config{AdminToken: adminToken, IngestToken: ingestToken, GuestToken: guestToken}, nil); err != nil {
		t.Fatal(err)
	}
	seedBisectable(t, pool, "inv_admins", "COMPLETED", "MATCHED", sha["c3"])
	b := newBrowser(t, ts, guestToken)
	b.do(http.MethodGet, "/api/v1/demo/status", "", "")
	r := b.do(http.MethodPost, bisectPath("inv_admins"), "", `{"good_commit":"`+sha["c0"]+`"}`)
	if r.status != 403 || r.body["code"] != "NOT_YOUR_INVESTIGATION" {
		t.Fatalf("guest = %d %v", r.status, r.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM bisects`); n != 0 {
		t.Fatalf("%d bisects", n)
	}
}

// The handler maps the service's refusals without a router (no principal reaches it unscoped).
func TestBisect_HandlerWithoutService(t *testing.T) {
	srv := &httpapi.Server{}
	out, err := srv.GetBisect(context.Background(), gen.GetBisectRequestObject{InvestigationId: "inv_x"})
	if err == nil {
		t.Fatalf("got %#v, want the not-implemented error", out)
	}
}
