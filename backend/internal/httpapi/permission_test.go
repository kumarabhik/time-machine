package httpapi_test

// P2-21 step 3 (design §18.2): every endpoint requires a permission, and the router enforces it.
// A viewer reads but never starts; a developer starts; a user with no membership in the project's
// organization gets nothing; guests keep DEC-063; ingest tokens reach only the ingest routes.

import (
	"context"
	"net/http"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/httpapi"
)

func TestEveryOperationHasARequiredPermission(t *testing.T) {
	ops := httpapi.OperationPermissions()
	for _, op := range httpapi.Operations() {
		if _, ok := ops[op]; !ok {
			t.Errorf("operation %s has no required permission: it would be refused for everyone, decide it", op)
		}
	}
	for op := range ops {
		found := false
		for _, o := range httpapi.Operations() {
			found = found || o == op
		}
		if !found {
			t.Errorf("permission listed for unknown operation %s", op)
		}
	}
}

func TestTheRouterEnforcesThePermissionTable(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	pool := poolFor(t, ts)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_view', 'v@x.test', 'V', 'admin'), ('usr_dev', 'd@x.test', 'D', 'viewer'), ('usr_out', 'o@x.test', 'O', 'admin')`,
		`INSERT INTO organizations (id, name) VALUES ('org_other', 'other')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_view', 'viewer'), ('org_default', 'usr_dev', 'developer'), ('org_other', 'usr_out', 'admin')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_view', 'prj_demo', 'usr_view', 'admin', '` + auth.HashToken("tok-viewer") + `'),
			('t_dev', 'prj_demo', 'usr_dev', 'admin', '` + auth.HashToken("tok-developer") + `'),
			('t_out', 'prj_demo', 'usr_out', 'admin', '` + auth.HashToken("tok-outsider") + `')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	read := func(token string) int {
		return call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", token, nil).status
	}
	start := func(token, key string) resp {
		return startInvestigation(t, ts, inc, key, token, `{"mode":"reproduce_only"}`)
	}
	for _, tc := range []struct {
		name          string
		token         string
		read, started int
	}{
		{"viewer", "tok-viewer", 200, http.StatusForbidden},
		{"outsider (admin of another organization)", "tok-outsider", http.StatusForbidden, http.StatusForbidden},
		{"ingest token", ingestToken, http.StatusUnauthorized, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := read(tc.token); got != tc.read {
				t.Errorf("read = %d, want %d", got, tc.read)
			}
			r := start(tc.token, "k-"+tc.token)
			if r.status != tc.started {
				t.Errorf("start = %d %v, want %d", r.status, r.body, tc.started)
			}
			if tc.started == http.StatusForbidden && r.code() != "FORBIDDEN" {
				t.Errorf("code = %s, want FORBIDDEN", r.code())
			}
		})
	}
	dev := start("tok-developer", "k-dev")
	if dev.status != http.StatusAccepted {
		t.Fatalf("developer start = %d %v", dev.status, dev.body)
	}
	id := dev.body["investigation_id"].(string)
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", "tok-viewer", nil); r.status != http.StatusForbidden {
		t.Errorf("viewer cancel = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id, "tok-viewer", nil); r.status != 200 {
		t.Errorf("viewer read of the investigation = %d", r.status)
	}
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", "tok-developer", nil); r.status != http.StatusAccepted {
		t.Errorf("developer cancel = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil); r.status != http.StatusAccepted {
		t.Errorf("admin cancel = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/healthz", "", nil); r.status != 200 {
		t.Errorf("health needs no permission: %d", r.status)
	}
}
