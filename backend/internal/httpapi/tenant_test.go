package httpapi_test

// P2-21 step 4 (design §18.1 "cross-tenant access"): an admin of another organization, with its
// own project and token, sees nothing of the demo organization: its incidents list is empty, and
// every investigation read or write answers 404, so it cannot even learn that an ID exists.

import (
	"context"
	"net/http"
	"testing"

	"timemachine/backend/internal/auth"
)

func TestAnotherOrganizationSeesNothing(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	pool := poolFor(t, ts)
	ctx := context.Background()
	started := startInvestigation(t, ts, inc, "k-own", adminToken, `{"mode":"reproduce_only"}`)
	if started.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", started.status, started.body)
	}
	id := started.body["investigation_id"].(string)
	for _, s := range []string{
		`INSERT INTO organizations (id, name) VALUES ('org_b', 'b')`,
		`INSERT INTO projects (id, name, organization_id) VALUES ('prj_b', 'project b', 'org_b')`,
		`INSERT INTO users (id, email, name, role) VALUES ('usr_b', 'b@x.test', 'B', 'admin')`,
		`INSERT INTO memberships (organization_id, user_id, role, can_create_pr) VALUES ('org_b', 'usr_b', 'admin', true)`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES ('t_b', 'prj_b', 'usr_b', 'admin', '` + auth.HashToken("tok-org-b") + `')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	const other = "tok-org-b"
	if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", other, nil); r.status != 200 || len(r.body["items"].([]any)) != 0 {
		t.Errorf("incidents of another organization = %d %v, want 200 and none", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/timeline", other, nil); r.status != http.StatusNotFound {
		t.Errorf("timeline of another organization = %d", r.status)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/incidents/"+inc, other, nil); r.status != http.StatusNotFound {
		t.Errorf("incident of another organization = %d", r.status)
	}
	// /branches (P2-01) is not built yet and answers 501 to everyone; P2-01 adds it here.
	for _, path := range []string{"", "/manifest", "/feasibility", "/results", "/trial", "/patches", "/report", "/certificate.pdf", "/export?format=go"} {
		if r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+path, other, nil); r.status != http.StatusNotFound {
			t.Errorf("GET investigation%s of another organization = %d %v, want 404", path, r.status, r.body)
		}
	}
	// The SSE stream: a real browser keeps it open, so read only the status line.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/investigations/"+id+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+other)
	if res, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("event stream of another organization = %d, want 404", res.StatusCode)
		}
	}
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", other, nil); r.status != http.StatusNotFound {
		t.Errorf("cancel of another organization's investigation = %d", r.status)
	}
	if r := startInvestigation(t, ts, inc, "k-other", other, `{"mode":"reproduce_only"}`); r.status != http.StatusNotFound {
		t.Errorf("start on another organization's incident = %d %v", r.status, r.body)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM investigations WHERE id = $1`, id).Scan(&status); err != nil || status == "CANCELLED" || status == "CANCELLING" {
		t.Errorf("the investigation changed: %s %v", status, err)
	}
}
