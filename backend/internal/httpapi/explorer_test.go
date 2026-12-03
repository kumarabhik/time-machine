package httpapi_test

// P2-12 and P2-16: the dependency graph and trace correlation, readable with view, 404 for any
// project that is not the caller's.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/explorer"
	"timemachine/backend/internal/httpapi"
)

func TestExplorer_HTTP(t *testing.T) {
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Explorer = &explorer.Service{Pool: s.Deployments.Pool, Regs: s.Regs}
	})
	pool := poolFor(t, ts)
	trace := strings.Repeat("e", 32)
	// Two events of the demo project's payment-service sharing a trace.
	if r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(
		event("tr1", func(e map[string]any) { e["trace_id"] = trace }),
		event("tr2", func(e map[string]any) {
			e["trace_id"] = trace
			e["event_type"] = "http_request_completed"
			delete(e, "error")
		}),
	)); r.status != 202 {
		t.Fatalf("ingest = %d %v", r.status, r.body)
	}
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
	base := "/api/v1/projects/prj_demo"
	for _, tc := range []struct {
		name, path, token string
		status            int
	}{
		{"graph, viewer", base + "/dependency-graph", "tok-view", 200},
		{"traces, viewer", base + "/traces", "tok-view", 200},
		{"trace, viewer", base + "/traces/" + trace, "tok-view", 200},
		{"graph, another organization", base + "/dependency-graph", "tok-org-b", 404},
		{"traces, another organization", base + "/traces", "tok-org-b", 404},
		{"trace, another organization", base + "/traces/" + trace, "tok-org-b", 404},
		{"trace, unknown", base + "/traces/" + strings.Repeat("f", 32), adminToken, 404},
		{"trace, malformed", base + "/traces/ABC", adminToken, 400},
		{"limit 1", base + "/traces?limit=1", adminToken, 200},
		{"limit 100", base + "/traces?limit=100", adminToken, 200},
		{"limit 0", base + "/traces?limit=0", adminToken, 400},
		{"limit -1", base + "/traces?limit=-1", adminToken, 400},
		{"limit 101", base + "/traces?limit=101", adminToken, 400},
		{"no token", base + "/traces", "", 401},
		{"ingest token", base + "/dependency-graph", ingestToken, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r := call(t, ts, http.MethodGet, tc.path, tc.token, nil); r.status != tc.status {
				t.Fatalf("got %d %v, want %d", r.status, r.body, tc.status)
			}
		})
	}

	tr := call(t, ts, http.MethodGet, base+"/traces/"+trace, adminToken, nil)
	events, _ := tr.body["events"].([]any)
	if tr.body["trace_id"] != trace || len(events) != 2 || fmt.Sprint(tr.body["services"]) != "[payment-service]" {
		t.Fatalf("trace %v", tr.body)
	}
	l := call(t, ts, http.MethodGet, base+"/traces", adminToken, nil)
	items, _ := l.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["events"] != float64(2) || items[0].(map[string]any)["failures"] != float64(1) {
		t.Fatalf("traces %v", l.body)
	}
	g := call(t, ts, http.MethodGet, base+"/dependency-graph", adminToken, nil)
	svcs, _ := g.body["services"].([]any)
	if len(svcs) != 1 || svcs[0].(map[string]any)["service"] != "payment-service" || len(svcs[0].(map[string]any)["dependencies"].([]any)) == 0 {
		t.Fatalf("graph %v", g.body)
	}
}

func TestExplorer_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	for _, p := range []string{"/dependency-graph", "/traces", "/traces/" + strings.Repeat("e", 32)} {
		if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo"+p, adminToken, nil); r.status != 501 {
			t.Errorf("%s = %d", p, r.status)
		}
	}
}
