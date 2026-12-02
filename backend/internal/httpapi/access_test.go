package httpapi_test

// P2-21 step 6: GET /me says who the caller is; admins (configure) manage the members of their own
// organization; the last admin can be neither demoted nor removed (no lockout); another
// organization's ID is 404; every membership change is audited.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"timemachine/backend/internal/auth"
)

func send(t *testing.T, method, url, token string, body any) resp {
	t.Helper()
	var buf []byte
	if body != nil {
		var err error
		if buf, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	req, _ := http.NewRequest(method, url, bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return resp{status: r.StatusCode, body: m}
}

func perms(r resp) []string {
	var out []string
	for _, p := range r.body["permissions"].([]any) {
		out = append(out, p.(string))
	}
	slices.Sort(out)
	return out
}

func TestAccess_MeAndMembers(t *testing.T) {
	ts, _ := demoAPI(t, guestDefaults())
	pool := poolFor(t, ts)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_dev', 'd@x.test', 'Dev', 'viewer'), ('usr_new', 'n@x.test', 'New', 'viewer')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_dev', 'viewer')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES ('t_dev', 'prj_demo', 'usr_dev', 'admin', '` + auth.HashToken("tok-dev") + `')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	base := ts.URL + "/api/v1"
	me := send(t, http.MethodGet, base+"/me", adminToken, nil)
	if me.status != 200 || me.body["role"] != "admin" || me.body["organization_id"] != "org_default" || me.body["token_kind"] != "user" ||
		me.body["can_create_pr"] != false || !slices.Equal(perms(me), []string{"configure", "review_patch", "start_investigation", "view"}) {
		t.Fatalf("admin /me = %d %v", me.status, me.body)
	}
	if g := newBrowser(t, ts, guestToken).do(http.MethodGet, "/api/v1/me", "", ""); g.status != 200 || g.body["token_kind"] != "guest" || g.body["role"] != nil {
		t.Errorf("guest /me = %d %v", g.status, g.body)
	}

	members := base + "/organizations/org_default/members"
	if r := send(t, http.MethodGet, members, "tok-dev", nil); r.status != http.StatusForbidden {
		t.Errorf("a viewer lists members: %d", r.status)
	}
	if r := send(t, http.MethodGet, base+"/organizations/org_other/members", adminToken, nil); r.status != http.StatusNotFound {
		t.Errorf("another organization's members = %d, want 404", r.status)
	}
	if r := send(t, http.MethodPut, members+"/usr_dev", adminToken, map[string]any{"role": "developer", "can_create_pr": true}); r.status != 200 ||
		r.body["role"] != "developer" || r.body["can_create_pr"] != true || r.body["email"] != "d@x.test" {
		t.Fatalf("set developer = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodGet, base+"/me", "tok-dev", nil); !slices.Contains(perms(r), "create_pr") || !slices.Contains(perms(r), "start_investigation") {
		t.Errorf("the developer's /me after the grant = %v", r.body)
	}
	if r := send(t, http.MethodPut, members+"/usr_missing", adminToken, map[string]any{"role": "viewer"}); r.status != http.StatusNotFound {
		t.Errorf("set an unknown user = %d", r.status)
	}
	if r := send(t, http.MethodPut, members+"/usr_new", adminToken, map[string]any{"role": "viewer"}); r.status != 200 || r.body["can_create_pr"] != false {
		t.Errorf("add a member = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodGet, members, adminToken, nil); r.status != 200 || len(r.body["items"].([]any)) != 3 {
		t.Errorf("members = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodPut, members+"/usr_admin", adminToken, map[string]any{"role": "viewer"}); r.status != http.StatusConflict || r.code() != "LAST_ADMIN" {
		t.Errorf("demote the last admin = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodDelete, members+"/usr_admin", adminToken, nil); r.status != http.StatusConflict || r.code() != "LAST_ADMIN" {
		t.Errorf("remove the last admin = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodDelete, members+"/usr_dev", adminToken, nil); r.status != http.StatusNoContent {
		t.Errorf("remove a member = %d %v", r.status, r.body)
	}
	if r := send(t, http.MethodDelete, members+"/usr_dev", adminToken, nil); r.status != http.StatusNotFound {
		t.Errorf("remove a non-member = %d", r.status)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", "tok-dev", nil); r.status != http.StatusForbidden {
		t.Errorf("a removed member still reads: %d", r.status)
	}
	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('SetMember', 'RemoveMember')`).Scan(&audited); err != nil || audited != 3 {
		t.Errorf("%d membership changes audited (%v), want 3 (two sets, one removal)", audited, err)
	}
}
