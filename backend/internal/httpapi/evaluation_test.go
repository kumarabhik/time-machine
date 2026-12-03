package httpapi_test

// P2-19 (design §23.2): GET /projects/{projectId}/evaluation, readable with view, 404 for any
// project that is not the caller's.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/evaluation"
	"timemachine/backend/internal/httpapi"
)

func TestEvaluation_HTTP(t *testing.T) {
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Evaluation = &evaluation.Service{Pool: s.Deployments.Pool, Now: func() time.Time { return now }}
	})
	pool := poolFor(t, ts)
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_view', 'v@x.test', 'V', 'viewer'), ('usr_b', 'b@x.test', 'B', 'admin')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_view', 'viewer')`,
		`INSERT INTO organizations (id, name) VALUES ('org_b', 'b')`,
		`INSERT INTO projects (id, name, organization_id) VALUES ('prj_b', 'project b', 'org_b')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_b', 'usr_b', 'admin')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_view', 'prj_demo', 'usr_view', 'admin', '` + auth.HashToken("tok-view") + `'),
			('t_b', 'prj_b', 'usr_b', 'admin', '` + auth.HashToken("tok-org-b") + `')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	path := func(p string) string { return "/api/v1/projects/" + p + "/evaluation" }
	for _, tc := range []struct {
		name, project, token string
		status               int
	}{
		{"admin", "prj_demo", adminToken, 200},
		{"viewer", "prj_demo", "tok-view", 200},
		{"another organization's admin", "prj_demo", "tok-org-b", 404},
		{"that admin's own project", "prj_b", "tok-org-b", 200},
		{"an unknown project", "prj_nope", adminToken, 404},
		{"no token", "prj_demo", "", 401},
		{"ingest token", "prj_demo", ingestToken, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := call(t, ts, http.MethodGet, path(tc.project), tc.token, nil)
			if r.status != tc.status {
				t.Fatalf("got %d %v, want %d", r.status, r.body, tc.status)
			}
			if tc.status == 200 && (r.body["project_id"] != tc.project || r.body["generated_at"] == nil) {
				t.Fatalf("body %v", r.body)
			}
		})
	}
	r := call(t, ts, http.MethodGet, path("prj_demo"), adminToken, nil)
	rates, _ := r.body["rates"].([]any)
	gaps, _ := r.body["not_measured"].([]any)
	if len(rates) != 3 || len(gaps) != 6 || len(r.body["distributions"].([]any)) != 4 {
		t.Fatalf("summary %v", r.body)
	}
	for _, x := range rates {
		rate := x.(map[string]any)
		// An empty project has no rate and no interval, only the statement.
		if rate["n"] != float64(0) || rate["rate"] != nil || rate["ci_low"] != nil || rate["statement"] != "no data (0 of 0)" {
			t.Errorf("empty project rate %v", rate)
		}
	}
}

func TestEvaluation_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/evaluation", adminToken, nil); r.status != 501 {
		t.Fatalf("got %d", r.status)
	}
}
