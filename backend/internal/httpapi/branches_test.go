package httpapi_test

// P2-01 (design A24.2): POST and GET /investigations/{id}/branches.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"timemachine/backend/internal/auth"
)

const (
	branchFailing = "13503ddd5ed2a448ec495779557c4db7c620e62f"
	branchOther   = "f7f87e9402521c19d7f340bf946f9e32b740cef5"
)

// readyInvestigation starts an investigation and puts it where branches are allowed: a stored
// manifest and a reproduced baseline.
func readyInvestigation(t *testing.T, ts *httptest.Server, inc string) string {
	t.Helper()
	r := startInvestigation(t, ts, inc, "k-branch", adminToken, `{"mode":"reproduce_only"}`)
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	id := r.body["investigation_id"].(string)
	pool := poolFor(t, ts)
	for _, s := range []string{
		`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		 VALUES ('man_b', '` + id + `', 1, '{"source":{"commit_sha":"` + branchFailing + `"}}', 'sha256:` + strings.Repeat("a", 64) + `', 'APPROXIMATE', '{}')`,
		`UPDATE investigations SET status = 'ANALYZING' WHERE id = '` + id + `'`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func commitBody(label, sha string) []byte {
	b, _ := json.Marshal(map[string]any{"kind": "COMMIT", "label": label, "commit_sha": sha})
	return b
}

func TestBranchesCreateAndList(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := readyInvestigation(t, ts, inc)
	url := "/api/v1/investigations/" + id + "/branches"

	if r := call(t, ts, http.MethodGet, url, adminToken, nil); r.status != 200 || len(r.body["items"].([]any)) != 0 {
		t.Fatalf("empty list = %d %v", r.status, r.body)
	}
	first := call(t, ts, http.MethodPost, url, adminToken, commitBody("the previous commit", branchOther))
	if first.status != http.StatusAccepted {
		t.Fatalf("create = %d %v", first.status, first.body)
	}
	b := first.body
	delta, _ := b["delta"].(map[string]any)
	if !strings.HasPrefix(b["branch_id"].(string), "br_") || b["investigation_id"] != id || b["parent"] != "baseline" || b["kind"] != "COMMIT" ||
		b["label"] != "the previous commit" || b["status"] != "QUEUED" || b["fidelity"] != "APPROXIMATE" || delta["commit_sha"] != branchOther ||
		!strings.HasPrefix(b["delta_hash"].(string), "sha256:") || len(b["assumptions"].([]any)) == 0 || b["created_at"] == nil || b["result"] != nil {
		t.Fatalf("branch = %v", b)
	}

	// The same delta under another label is the same branch.
	again := call(t, ts, http.MethodPost, url, adminToken, commitBody("another name", branchOther))
	if again.status != http.StatusAccepted || again.body["branch_id"] != b["branch_id"] || again.body["label"] != "the previous commit" {
		t.Fatalf("repeat = %d %v", again.status, again.body)
	}
	over := call(t, ts, http.MethodPost, url, adminToken, []byte(`{"kind":"REQUEST_OVERRIDE","label":"one installment","request_override":{"body":{"installments":1}}}`))
	if over.status != http.StatusAccepted || over.body["kind"] != "REQUEST_OVERRIDE" {
		t.Fatalf("override = %d %v", over.status, over.body)
	}
	list := call(t, ts, http.MethodGet, url, adminToken, nil)
	items := list.body["items"].([]any)
	if list.status != 200 || len(items) != 2 || items[0].(map[string]any)["branch_id"] != b["branch_id"] || items[1].(map[string]any)["branch_id"] != over.body["branch_id"] {
		t.Fatalf("list = %d %v", list.status, list.body)
	}
}

func TestBranchesRefusals(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := readyInvestigation(t, ts, inc)
	url := "/api/v1/investigations/" + id + "/branches"

	cases := []struct {
		name   string
		body   []byte
		status int
		code   string
	}{
		{"the failing commit itself", commitBody("same", branchFailing), http.StatusBadRequest, "INVALID_BRANCH"},
		{"an override that changes nothing", []byte(`{"kind":"REQUEST_OVERRIDE","label":"x","request_override":{"headers":{}}}`), http.StatusBadRequest, "INVALID_BRANCH"},
		{"a commit that is not 40 hex characters (the contract refuses it)", commitBody("short", "f7f87e9"), http.StatusUnprocessableEntity, "VALIDATION_FAILED"},
		{"a missing label (the contract refuses it)", []byte(`{"kind":"COMMIT","commit_sha":"` + branchOther + `"}`), http.StatusUnprocessableEntity, "VALIDATION_FAILED"},
		{"a commit branch with an override", []byte(`{"kind":"COMMIT","label":"x","commit_sha":"` + branchOther + `","request_override":{"path":"/a"}}`), http.StatusBadRequest, "INVALID_BRANCH"},
	}
	for _, c := range cases {
		r := call(t, ts, http.MethodPost, url, adminToken, c.body)
		if r.status != c.status || (c.code != "" && r.code() != c.code) {
			t.Errorf("%s = %d %v, want %d %s", c.name, r.status, r.body, c.status, c.code)
		}
	}

	if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_missing/branches", adminToken, nil); r.status != http.StatusNotFound {
		t.Errorf("list of a missing investigation = %d", r.status)
	}
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/inv_missing/branches", adminToken, commitBody("x", branchOther)); r.status != http.StatusNotFound {
		t.Errorf("create on a missing investigation = %d", r.status)
	}

	// At most five; a sixth distinct delta is refused, an existing one is still answered.
	for i := 0; i < 5; i++ {
		sha := branchOther[:39] + string("12345"[i])
		if r := call(t, ts, http.MethodPost, url, adminToken, commitBody("c", sha)); r.status != http.StatusAccepted {
			t.Fatalf("branch %d = %d %v", i, r.status, r.body)
		}
	}
	if r := call(t, ts, http.MethodPost, url, adminToken, commitBody("c", branchOther[:39]+"6")); r.status != http.StatusConflict || r.code() != "BRANCH_LIMIT_REACHED" {
		t.Errorf("sixth = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodPost, url, adminToken, commitBody("c", branchOther[:39]+"1")); r.status != http.StatusAccepted {
		t.Errorf("an existing delta at the limit = %d %v", r.status, r.body)
	}
}

func TestBranchesNeedABaseline(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	r := startInvestigation(t, ts, inc, "k-early", adminToken, `{"mode":"reproduce_only"}`)
	id := r.body["investigation_id"].(string)
	res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/branches", adminToken, commitBody("x", branchOther))
	if res.status != http.StatusConflict || res.code() != "BRANCH_NOT_READY" {
		t.Fatalf("branch of an investigation that has not reproduced = %d %v", res.status, res.body)
	}
}

// A viewer reads branches but cannot ask for one; another organization sees nothing; asking is
// audited (A18.2).
func TestBranchesAccessAndAudit(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := readyInvestigation(t, ts, inc)
	pool := poolFor(t, ts)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_view', 'v@x.test', 'V', 'admin'), ('usr_b', 'b@x.test', 'B', 'admin')`,
		`INSERT INTO organizations (id, name) VALUES ('org_b', 'b')`,
		`INSERT INTO projects (id, name, organization_id) VALUES ('prj_b', 'project b', 'org_b')`,
		`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_view', 'viewer'), ('org_b', 'usr_b', 'admin')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_view', 'prj_demo', 'usr_view', 'admin', '` + auth.HashToken("tok-viewer") + `'),
			('t_b', 'prj_b', 'usr_b', 'admin', '` + auth.HashToken("tok-org-b") + `')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	url := "/api/v1/investigations/" + id + "/branches"
	if r := call(t, ts, http.MethodPost, url, "tok-viewer", commitBody("x", branchOther)); r.status != http.StatusForbidden {
		t.Errorf("viewer create = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, url, "tok-viewer", nil); r.status != 200 {
		t.Errorf("viewer list = %d", r.status)
	}
	if r := call(t, ts, http.MethodPost, url, "tok-org-b", commitBody("x", branchOther)); r.status != http.StatusNotFound {
		t.Errorf("another organization's create = %d %v", r.status, r.body)
	}
	if r := call(t, ts, http.MethodGet, url, "tok-org-b", nil); r.status != http.StatusNotFound {
		t.Errorf("another organization's list = %d %v", r.status, r.body)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM branches`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d branches stored by refused requests", n)
	}

	audit := func() int {
		var c int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'CreateBranch' AND resource_id = $1 AND metadata->>'investigation_id' = $1`, id).Scan(&c)
		return c
	}
	if audit() != 0 {
		t.Fatal("a refused request was audited")
	}
	if r := call(t, ts, http.MethodPost, url, adminToken, commitBody("x", branchOther)); r.status != http.StatusAccepted {
		t.Fatalf("create = %d %v", r.status, r.body)
	}
	if audit() != 1 {
		t.Errorf("audit rows for CreateBranch = %d, want 1", audit())
	}
}

// Branch runs are served with the branch, not as one of the trial's timelines: /results keeps to
// the run types of the contract.
func TestResultsLeaveOutBranchRuns(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := readyInvestigation(t, ts, inc)
	pool := poolFor(t, ts)
	for _, s := range []string{
		`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, outcome) VALUES ('run_base', 'man_b', 'BASELINE', 'COMPLETED', '{}')`,
		`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, outcome) VALUES ('run_branch', 'man_b', 'BRANCH', 'COMPLETED', '{}')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/results", adminToken, nil)
	runs, _ := r.body["runs"].([]any)
	if r.status != 200 || len(runs) != 1 || runs[0].(map[string]any)["run_type"] != "BASELINE" {
		t.Fatalf("results = %d %v", r.status, r.body)
	}
}
