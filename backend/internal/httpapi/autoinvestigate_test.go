package httpapi_test

// P2-14: GET /projects/{projectId}/auto-investigation reports the monitor's status, read-only.

import (
	"context"
	"net/http"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/autoinvestigate"
	"timemachine/backend/internal/httpapi"
)

func TestAutoInvestigation_HTTP(t *testing.T) {
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.AutoInvestigation = &autoinvestigate.Monitor{Pool: s.Deployments.Pool,
			Config: autoinvestigate.Config{Enabled: true, Mode: "reproduce_only", MaxPerHour: 3, Lookback: autoinvestigate.DefaultLookback, UserID: "usr_admin"}}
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
	path := "/api/v1/projects/prj_demo/auto-investigation"
	for _, tc := range []struct {
		name, token string
		status      int
	}{
		{"viewer", "tok-view", 200}, {"another organization", "tok-org-b", 404}, {"no token", "", 401}, {"ingest token", ingestToken, 401},
	} {
		if r := call(t, ts, http.MethodGet, path, tc.token, nil); r.status != tc.status {
			t.Errorf("%s: %d %v, want %d", tc.name, r.status, r.body, tc.status)
		}
	}
	r := call(t, ts, http.MethodGet, path, adminToken, nil)
	if r.status != 200 || r.body["enabled"] != true || r.body["mode"] != "reproduce_only" || r.body["max_per_hour"] != float64(3) ||
		r.body["lookback_hours"] != float64(24) || r.body["started_last_hour"] != float64(0) {
		t.Fatalf("status %d %v", r.status, r.body)
	}
	// No other method exists: the monitor is configured on the server only.
	if r := call(t, ts, http.MethodPost, path, adminToken, []byte(`{"enabled":true}`)); r.status == 200 || r.status == 202 {
		t.Fatalf("POST accepted: %d", r.status)
	}
}

func TestAutoInvestigation_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/auto-investigation", adminToken, nil); r.status != 501 {
		t.Fatalf("got %d", r.status)
	}
}
