package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/jury"
	"timemachine/backend/internal/project"
)

func juryPath(id string) string { return "/api/v1/investigations/" + id + "/jury" }

// seedVerdict gives investigation id a stored PROVEN verdict with a certificate.
func seedVerdict(t *testing.T, pool *pgxpool.Pool, id, verdict string) {
	t.Helper()
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_` + id + `', 'full', '` + id + `', 'sha256:c', '[]')`,
		`INSERT INTO verdicts (id, investigation_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
			VALUES ('vrd_` + id + `', '` + id + `', 1, '` + verdict + `', 'pol_` + id + `', '{"holdout_suite": {"State": "PASS"}}', 'sha256:m', 'sha256:t',
			jsonb_build_object('scope', 'scope sentence', 'certificate', jsonb_build_object('verdict', '` + verdict + `', 'human_decision', 'PENDING')))`,
		`UPDATE investigations SET candidate_verdict = '` + verdict + `' WHERE id = '` + id + `'`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s[:40], err)
		}
	}
}

func juryAPI(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	cfg := guestDefaults()
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Demo = &demo.Service{Pool: s.Investigations.Pool, Config: *cfg}
		s.LLMMode = cfg.Mode
		s.Jury = &jury.Service{Pool: s.Deployments.Pool}
	})
	pool := poolFor(t, ts)
	ctx := context.Background()
	if err := project.Bootstrap(ctx, pool, project.Config{AdminToken: adminToken, IngestToken: ingestToken, GuestToken: guestToken}, nil); err != nil {
		t.Fatal(err)
	}
	sha := demoCommits(t)
	seedBisectable(t, pool, "inv_proven", "COMPLETED", "MATCHED", sha["c3"])
	seedVerdict(t, pool, "inv_proven", "PROVEN")
	seedBisectable(t, pool, "inv_busy", "VALIDATING", "MATCHED", sha["c3"])
	seedVerdict(t, pool, "inv_busy", "GUILTY")
	seedBisectable(t, pool, "inv_noverdict", "COMPLETED", "MATCHED", sha["c3"])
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

func TestJury_WhoMayDecide(t *testing.T) {
	ts, pool := juryAPI(t)
	body := []byte(`{"action":"REJECT","reason":"retries double-credit"}`)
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
		t.Run(tc.name, func(t *testing.T) {
			if r := call(t, ts, http.MethodPost, juryPath("inv_proven"), tc.token, body); r.status != tc.post {
				t.Errorf("post = %d %v, want %d", r.status, r.body, tc.post)
			}
			if r := call(t, ts, http.MethodGet, juryPath("inv_proven"), tc.token, nil); r.status != tc.get {
				t.Errorf("get = %d %v, want %d", r.status, r.body, tc.get)
			}
		})
	}
	if r := guest.do(http.MethodPost, juryPath("inv_proven"), "", string(body)); r.status != 403 || r.body["code"] != "FORBIDDEN" {
		t.Errorf("guest post = %d %v", r.status, r.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM jury_actions`); n != 0 {
		t.Fatalf("refused callers wrote %d actions", n)
	}

	for _, tok := range []string{"tok-dev", adminToken} {
		r := call(t, ts, http.MethodPost, juryPath("inv_proven"), tok, body)
		if r.status != 201 || r.body["overrides_judge"] != true || r.body["judge_verdict"] != "PROVEN" || r.body["action"] != "REJECT" {
			t.Fatalf("%s post = %d %v", tok, r.status, r.body)
		}
	}
	got := call(t, ts, http.MethodGet, juryPath("inv_proven"), "tok-view", nil)
	judge, _ := got.body["judge"].(map[string]any)
	if got.status != 200 || got.body["human_decision"] != "REJECTED" || len(got.body["actions"].([]any)) != 2 || judge["verdict"] != "PROVEN" {
		t.Fatalf("record = %d %v", got.status, got.body)
	}
}

func TestJury_Refusals(t *testing.T) {
	ts, pool := juryAPI(t)
	for _, tc := range []struct {
		name, id, body string
		status         int
		code           string
	}{
		{"not JSON", "inv_proven", `{`, 400, "MALFORMED_JSON"},
		{"no action", "inv_proven", `{"reason":"x"}`, 422, "VALIDATION_FAILED"},
		{"unknown action", "inv_proven", `{"action":"OVERRULE","reason":"x"}`, 422, "VALIDATION_FAILED"},
		{"no reason", "inv_proven", `{"action":"ACCEPT"}`, 422, "VALIDATION_FAILED"},
		{"empty reason", "inv_proven", `{"action":"ACCEPT","reason":""}`, 422, "VALIDATION_FAILED"},
		{"whitespace reason", "inv_proven", `{"action":"ACCEPT","reason":"   "}`, 422, "VALIDATION_FAILED"},
		{"reason over 2000", "inv_proven", `{"action":"ACCEPT","reason":"` + strings.Repeat("x", 2001) + `"}`, 422, "VALIDATION_FAILED"},
		{"malformed check", "inv_proven", `{"action":"COMMENT","reason":"x","check":"Holdout Suite"}`, 422, "VALIDATION_FAILED"},
		{"unknown field", "inv_proven", `{"action":"ACCEPT","reason":"x","verdict":"PROVEN"}`, 422, "VALIDATION_FAILED"},
		{"a check the verdict lacks", "inv_proven", `{"action":"COMMENT","reason":"x","check":"made_up"}`, 422, "UNKNOWN_CHECK"},
		{"unknown investigation", "inv_nope", `{"action":"ACCEPT","reason":"x"}`, 404, "NOT_FOUND"},
		{"still running", "inv_busy", `{"action":"ACCEPT","reason":"x"}`, 409, "INVESTIGATION_ACTIVE"},
		{"no verdict", "inv_noverdict", `{"action":"ACCEPT","reason":"x"}`, 409, "NO_VERDICT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := call(t, ts, http.MethodPost, juryPath(tc.id), adminToken, []byte(tc.body))
			if r.status != tc.status || r.code() != tc.code {
				t.Fatalf("got %d %v, want %d %s", r.status, r.body, tc.status, tc.code)
			}
		})
	}
	if n := countRows(t, pool, `SELECT count(*) FROM jury_actions`) + countRows(t, pool, `SELECT count(*) FROM audit_events WHERE action LIKE 'jury.%'`); n != 0 {
		t.Fatalf("refusals wrote %d rows", n)
	}
	// Exactly 2000 characters is accepted.
	if r := call(t, ts, http.MethodPost, juryPath("inv_proven"), adminToken, []byte(`{"action":"COMMENT","reason":"`+strings.Repeat("x", 2000)+`","check":"holdout_suite"}`)); r.status != 201 {
		t.Fatalf("2000 characters = %d %v", r.status, r.body)
	}
	// No verdict: the record still answers, without a judge.
	if r := call(t, ts, http.MethodGet, juryPath("inv_noverdict"), adminToken, nil); r.status != 200 || r.body["judge"] != nil || r.body["human_decision"] != "PENDING" {
		t.Fatalf("record without verdict = %d %v", r.status, r.body)
	}
}

// The override cannot alter the Judge's stored verdict: the certificate and scope in the report,
// the candidate_verdict dimension and the verdict row are the same before and after; only the
// human_decision dimension and a new ledger line change.
func TestJury_OverrideLeavesTheJudgesVerdictAlone(t *testing.T) {
	ts, pool := juryAPI(t)
	report := func() map[string]any {
		r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_proven/report", adminToken, nil)
		if r.status != 200 {
			t.Fatalf("report = %d %v", r.status, r.body)
		}
		return r.body
	}
	row := func() string {
		var s string
		if err := pool.QueryRow(context.Background(), `SELECT to_jsonb(v)::text FROM verdicts v WHERE id = 'vrd_inv_proven'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before, beforeRow := report(), row()
	if r := call(t, ts, http.MethodPost, juryPath("inv_proven"), adminToken, []byte(`{"action":"REJECT","reason":"not convinced"}`)); r.status != 201 {
		t.Fatalf("override = %d %v", r.status, r.body)
	}
	after, afterRow := report(), row()
	for _, k := range []string{"certificate", "scope_statement"} {
		b, _ := json.Marshal(before[k])
		a, _ := json.Marshal(after[k])
		if string(a) != string(b) || string(b) == "null" {
			t.Errorf("%s changed or missing: %s -> %s", k, b, a)
		}
	}
	if afterRow != beforeRow {
		t.Errorf("verdict row changed:\n%s\n%s", beforeRow, afterRow)
	}
	bd, ad := before["dimensions"].(map[string]any), after["dimensions"].(map[string]any)
	if bd["candidate_verdict"] != "PROVEN" || ad["candidate_verdict"] != "PROVEN" || bd["human_decision"] != "PENDING" || ad["human_decision"] != "REJECTED" {
		t.Errorf("dimensions before %v after %v", bd, ad)
	}
	ledger := after["ledger"].([]any)
	last := ledger[len(ledger)-1].(map[string]any)
	if len(ledger) != len(before["ledger"].([]any))+1 || last["source"] != "jury" || !strings.Contains(last["observed"].(string), "OVERRIDE") {
		t.Errorf("ledger %v", last)
	}
}

func TestJury_NotWiredIs501(t *testing.T) {
	ts := newAPI(t)
	if r := call(t, ts, http.MethodGet, juryPath("inv_x"), adminToken, nil); r.status != 501 {
		t.Fatalf("get = %d", r.status)
	}
	if r := call(t, ts, http.MethodPost, juryPath("inv_x"), adminToken, []byte(`{"action":"ACCEPT","reason":"x"}`)); r.status != 501 {
		t.Fatalf("post = %d", r.status)
	}
}
