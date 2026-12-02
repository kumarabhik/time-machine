package httpapi_test

// P2-08 (design FR32, §35.4): POST and GET /investigations/{id}/reproduction-trials.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"timemachine/backend/internal/auth"
)

// attemptedInvestigation starts an investigation and records that its baseline was replayed and
// did not match, which is what a reproduction trial repeats.
func attemptedInvestigation(t *testing.T, ts *httptest.Server, inc string) string {
	t.Helper()
	r := startInvestigation(t, ts, inc, "k-trial", adminToken, `{"mode":"reproduce_only"}`)
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	id := r.body["investigation_id"].(string)
	for _, s := range []string{
		`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		 VALUES ('man_t', '` + id + `', 1, '{}', 'sha256:` + strings.Repeat("a", 64) + `', 'APPROXIMATE', '{}')`,
		`UPDATE investigations SET status = 'INCONCLUSIVE', reproduction_status = 'MISMATCHED', completed_at = now() WHERE id = '` + id + `'`,
	} {
		if _, err := poolFor(t, ts).Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestReproductionTrialsStartAndList(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := attemptedInvestigation(t, ts, inc)
	url := "/api/v1/investigations/" + id + "/reproduction-trials"

	if r := call(t, ts, http.MethodGet, url, adminToken, nil); r.status != 200 || len(r.body["items"].([]any)) != 0 {
		t.Fatalf("empty list = %d %v", r.status, r.body)
	}
	r := call(t, ts, http.MethodPost, url, adminToken, []byte(`{"runs":3}`))
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	b := r.body
	runs, _ := b["runs"].([]any)
	if !strings.HasPrefix(b["trial_id"].(string), "rt_") || b["investigation_id"] != id || b["status"] != "RUNNING" || b["runs_requested"] != float64(3) ||
		len(runs) != 3 || runs[0].(map[string]any)["status"] != "QUEUED" || runs[2].(map[string]any)["run_no"] != float64(3) ||
		b["rate"] != nil || b["classification"] != nil || b["created_at"] == nil {
		t.Fatalf("trial = %v", b)
	}
	if again := call(t, ts, http.MethodPost, url, adminToken, nil); again.status != http.StatusConflict || again.code() != "TRIAL_RUNNING" {
		t.Errorf("second while running = %d %v", again.status, again.body)
	}

	// Finish it by hand as the run jobs would, then read the stored result back.
	pool := poolFor(t, ts)
	trial := b["trial_id"].(string)
	if _, err := pool.Exec(context.Background(), `UPDATE reproduction_trials SET status = 'COMPLETED', completed_at = now(),
		result = '{"classification":"INTERMITTENT","rate":{"reproduced":2,"observed":3,"lower":0.094,"upper":0.992,"confidence":0.95,"method":"clopper-pearson"},"infrastructure_errors":0,"statement":"Reproduced 2 of 3 runs"}'
		WHERE id = $1`, trial); err != nil {
		t.Fatal(err)
	}
	list := call(t, ts, http.MethodGet, url, adminToken, nil)
	item := list.body["items"].([]any)[0].(map[string]any)
	rate, _ := item["rate"].(map[string]any)
	if list.status != 200 || item["status"] != "COMPLETED" || item["classification"] != "INTERMITTENT" || rate["reproduced"] != float64(2) ||
		rate["observed"] != float64(3) || rate["method"] != "clopper-pearson" || item["statement"] != "Reproduced 2 of 3 runs" || item["completed_at"] == nil {
		t.Fatalf("list = %d %v", list.status, list.body)
	}
	if def := call(t, ts, http.MethodPost, url, adminToken, nil); def.status != http.StatusAccepted || def.body["runs_requested"] != float64(5) {
		t.Errorf("default runs = %d %v", def.status, def.body)
	}
	// The investigation is untouched.
	var st, repro string
	_ = pool.QueryRow(context.Background(), `SELECT status, reproduction_status FROM investigations WHERE id = $1`, id).Scan(&st, &repro)
	if st != "INCONCLUSIVE" || repro != "MISMATCHED" {
		t.Errorf("investigation %s %s", st, repro)
	}
}

func TestReproductionTrialsRefusals(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	r := startInvestigation(t, ts, inc, "k-early", adminToken, `{"mode":"reproduce_only"}`)
	early := r.body["investigation_id"].(string)
	if res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+early+"/reproduction-trials", adminToken, nil); res.status != http.StatusConflict || res.code() != "TRIAL_NOT_READY" {
		t.Errorf("before a baseline = %d %v", res.status, res.body)
	}
	if res := call(t, ts, http.MethodPost, "/api/v1/investigations/inv_missing/reproduction-trials", adminToken, nil); res.status != http.StatusNotFound {
		t.Errorf("missing investigation = %d", res.status)
	}
	if res := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_missing/reproduction-trials", adminToken, nil); res.status != http.StatusNotFound {
		t.Errorf("list of a missing investigation = %d", res.status)
	}
	finishAll(t, ts)
	id := attemptedInvestigation(t, ts, inc)
	for _, body := range []string{`{"runs":1}`, `{"runs":11}`, `{"runs":3,"commit_sha":"x"}`} {
		if res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/reproduction-trials", adminToken, []byte(body)); res.status != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %v, want the contract's 422", body, res.status, res.body)
		}
	}
	pool := poolFor(t, ts)
	for i := 0; i < 3; i++ {
		if res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/reproduction-trials", adminToken, []byte(`{"runs":2}`)); res.status != http.StatusAccepted {
			t.Fatalf("trial %d = %d %v", i+1, res.status, res.body)
		}
		if _, err := pool.Exec(context.Background(), `UPDATE reproduction_trials SET status = 'COMPLETED', completed_at = now(), result = '{"classification":"UNDETERMINED","infrastructure_errors":2,"statement":"x"}' WHERE status = 'RUNNING'`); err != nil {
			t.Fatal(err)
		}
	}
	if res := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/reproduction-trials", adminToken, nil); res.status != http.StatusConflict || res.code() != "TRIAL_LIMIT_REACHED" {
		t.Errorf("fourth = %d %v", res.status, res.body)
	}
}

// A viewer reads but cannot start; another organization sees nothing; a start is audited.
func TestReproductionTrialsAccessAndAudit(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	id := attemptedInvestigation(t, ts, inc)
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
	url := "/api/v1/investigations/" + id + "/reproduction-trials"
	if r := call(t, ts, http.MethodPost, url, "tok-viewer", nil); r.status != http.StatusForbidden {
		t.Errorf("viewer start = %d", r.status)
	}
	if r := call(t, ts, http.MethodGet, url, "tok-viewer", nil); r.status != 200 {
		t.Errorf("viewer list = %d", r.status)
	}
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		if r := call(t, ts, method, url, "tok-org-b", nil); r.status != http.StatusNotFound {
			t.Errorf("another organization %s = %d %v", method, r.status, r.body)
		}
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM reproduction_trials`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d trials stored by refused requests", n)
	}
	audit := func() int {
		var c int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'StartReproductionTrial' AND resource_id = $1`, id).Scan(&c)
		return c
	}
	if r := call(t, ts, http.MethodPost, url, adminToken, nil); r.status != http.StatusAccepted || audit() != 1 {
		t.Errorf("start = %d, audit rows %d", r.status, audit())
	}
}

// A guest may ask for a reproduction trial or a branch only on an investigation its own session
// started (the CB2 rule, design §32.13): an admin's investigation is refused and nothing is stored.
func TestGuestsActOnlyOnTheirOwnInvestigations(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	attempted := attemptedInvestigation(t, ts, inc) // started by the admin
	pool := poolFor(t, ts)
	if _, err := pool.Exec(context.Background(), `UPDATE investigations SET status = 'ANALYZING', completed_at = NULL WHERE id = $1`, attempted); err != nil {
		t.Fatal(err)
	}
	g := newBrowser(t, ts, guestToken)
	g.do(http.MethodGet, "/api/v1/demo/status", "", "")
	for _, c := range []struct{ path, body string }{
		{"/reproduction-trials", `{"runs":2}`},
		{"/branches", `{"kind":"COMMIT","label":"x","commit_sha":"` + branchOther + `"}`},
	} {
		r := g.do(http.MethodPost, "/api/v1/investigations/"+attempted+c.path, "", c.body)
		if r.status != http.StatusForbidden || r.body["code"] != "NOT_YOUR_INVESTIGATION" {
			t.Errorf("guest POST %s on the admin's investigation = %d %v", c.path, r.status, r.body)
		}
		if r := g.do(http.MethodGet, "/api/v1/investigations/"+attempted+c.path, "", ""); r.status != 200 {
			t.Errorf("guest GET %s = %d (reading stays allowed)", c.path, r.status)
		}
	}
	var trials, branches int
	_ = pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM reproduction_trials), (SELECT count(*) FROM branches)`).Scan(&trials, &branches)
	if trials != 0 || branches != 0 {
		t.Fatalf("refused guest requests stored %d trials and %d branches", trials, branches)
	}
}
