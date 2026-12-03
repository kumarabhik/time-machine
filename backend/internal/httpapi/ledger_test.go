package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/jury"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/project"
)

func ledgerPath(id, tail string) string { return "/api/v1/investigations/" + id + "/ledger/" + tail }

func ledgerAPI(t *testing.T, anchors *ledger.Anchors) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	cfg := guestDefaults()
	ts := newAPIWith(t, func(s *httpapi.Server) {
		s.Demo = &demo.Service{Pool: s.Investigations.Pool, Config: *cfg}
		s.LLMMode = cfg.Mode
		s.Jury = &jury.Service{Pool: s.Deployments.Pool}
		s.Anchors = anchors
	})
	pool := poolFor(t, ts)
	ctx := context.Background()
	if err := project.Bootstrap(ctx, pool, project.Config{AdminToken: adminToken, IngestToken: ingestToken, GuestToken: guestToken}, nil); err != nil {
		t.Fatal(err)
	}
	sha := demoCommits(t)
	seedBisectable(t, pool, "inv_proven", "COMPLETED", "MATCHED", sha["c3"])
	seedVerdict(t, pool, "inv_proven", "PROVEN")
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

func TestLedgerVerification_ChainsTheJuryEntryAndReportsATamper(t *testing.T) {
	ts, pool := ledgerAPI(t, &ledger.Anchors{Dir: t.TempDir()})
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"no token", "", 401}, {"ingest token", ingestToken, 401},
		{"viewer", "tok-view", 200}, {"developer", "tok-dev", 200}, {"admin", adminToken, 200},
		{"admin of another organization", "tok-org-b", 404},
	} {
		if r := call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), tc.token, nil); r.status != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, r.status, r.body, tc.want)
		}
	}
	if r := call(t, ts, http.MethodGet, ledgerPath("inv_nope", "verification"), adminToken, nil); r.status != 404 {
		t.Errorf("unknown investigation: %d", r.status)
	}

	r := call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), adminToken, nil)
	if r.body["status"] != "EMPTY" {
		t.Fatalf("a ledger with no entries: %v", r.body)
	}
	// A jury entry is written through ledger.Append like every other entry and must chain.
	if r := call(t, ts, http.MethodPost, juryPath("inv_proven"), "tok-dev", []byte(`{"action":"REJECT","reason":"not convinced"}`)); r.status != 201 {
		t.Fatalf("jury: %d %v", r.status, r.body)
	}
	r = call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), adminToken, nil)
	if r.body["status"] != "VALID" || r.body["chained"] != float64(1) || r.body["legacy"] != float64(0) || r.body["head_key"] != "E001" {
		t.Fatalf("after one jury entry: %v", r.body)
	}
	if as, _ := r.body["assumptions"].([]any); len(as) == 0 {
		t.Error("the verification states no assumptions")
	}

	for _, s := range []string{`ALTER TABLE evidence_ledger DISABLE TRIGGER evidence_ledger_append_only`, `UPDATE evidence_ledger SET observed = 'edited'`} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	r = call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), "tok-view", nil)
	f, _ := r.body["failure"].(map[string]any)
	if r.status != 200 || r.body["status"] != "BROKEN" || f["entry_key"] != "E001" {
		t.Fatalf("a tampered ledger: %d %v", r.status, r.body)
	}
}

func TestLedgerAnchor_OnlyAnAdminAnchorsAndABrokenChainIsRefused(t *testing.T) {
	dir := t.TempDir()
	ts, pool := ledgerAPI(t, &ledger.Anchors{Dir: dir})
	for _, tc := range []struct {
		name, token string
		want        int
	}{
		{"no token", "", 401}, {"viewer", "tok-view", 403}, {"developer", "tok-dev", 403},
		{"admin of another organization", "tok-org-b", 404},
	} {
		if r := call(t, ts, http.MethodPost, ledgerPath("inv_proven", "anchor"), tc.token, nil); r.status != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, r.status, r.body, tc.want)
		}
	}
	if r := call(t, ts, http.MethodPost, ledgerPath("inv_proven", "anchor"), adminToken, nil); r.status != 409 || r.body["code"] != "NOTHING_TO_ANCHOR" {
		t.Fatalf("an empty ledger: %d %v", r.status, r.body)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("refused callers wrote %d files", len(es))
	}

	if r := call(t, ts, http.MethodPost, juryPath("inv_proven"), "tok-dev", []byte(`{"action":"COMMENT","reason":"looks fine"}`)); r.status != 201 {
		t.Fatalf("jury: %d %v", r.status, r.body)
	}
	r := call(t, ts, http.MethodPost, ledgerPath("inv_proven", "anchor"), adminToken, nil)
	if r.status != 201 || r.body["head_key"] != "E001" || r.body["entries"] != float64(1) || r.body["location"] != "inv_proven.jsonl" {
		t.Fatalf("anchor: %d %v", r.status, r.body)
	}
	v := call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), adminToken, nil)
	a, _ := v.body["anchor"].(map[string]any)
	if v.body["status"] != "VALID" || a["status"] != "ANCHORED" || a["head_hash"] != r.body["head_hash"] {
		t.Fatalf("verification after the anchor: %v", v.body)
	}

	for _, s := range []string{`ALTER TABLE evidence_ledger DISABLE TRIGGER evidence_ledger_append_only`, `DELETE FROM evidence_ledger`} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	v = call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), adminToken, nil)
	a, _ = v.body["anchor"].(map[string]any)
	if v.body["status"] != "BROKEN" || a["status"] != "MISMATCH" {
		t.Fatalf("a deleted ledger passed the anchor: %v", v.body)
	}
	if r := call(t, ts, http.MethodPost, ledgerPath("inv_proven", "anchor"), adminToken, nil); r.status != 409 || r.body["code"] != "LEDGER_BROKEN" {
		t.Fatalf("anchoring a broken ledger: %d %v", r.status, r.body)
	}
}

func TestLedgerAnchor_WithoutAnAnchorStoreItAnswers501AndVerifyStillWorks(t *testing.T) {
	ts, _ := ledgerAPI(t, nil)
	if r := call(t, ts, http.MethodPost, ledgerPath("inv_proven", "anchor"), adminToken, nil); r.status != 501 {
		t.Errorf("anchor without a store: %d %v", r.status, r.body)
	}
	r := call(t, ts, http.MethodGet, ledgerPath("inv_proven", "verification"), adminToken, nil)
	a, _ := r.body["anchor"].(map[string]any)
	if r.status != 200 || a["status"] != "NOT_ANCHORED" {
		t.Errorf("verify without a store: %d %v", r.status, r.body)
	}
}
