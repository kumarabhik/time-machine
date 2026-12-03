package github_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/github"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/testdb"
)

const (
	service   = "payment-service"
	invID     = "inv_pr_test"
	patchID   = "pat_proven"
	guiltyID  = "pat_guilty"
	baseFile  = "refund/service.go"
	baseText  = "package refund\n\nfunc status() int {\n\treturn 422\n}\n"
	certScope = "PROVEN within stated scope: 5 protected, 7 adversarial and 6 holdout cases, each run 3 times"
)

var (
	prNow = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	edits = []patch.Edit{{Path: baseFile, Search: "return 422", Replace: "return 409"}}
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.test", "GIT_AUTHOR_DATE=2026-11-20T10:00:00Z", "GIT_COMMITTER_DATE=2026-11-20T10:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type prWorld struct {
	pool     *pgxpool.Pool
	svc      *github.PullRequests
	base     string
	treeHash string
	patched  string
}

// newPRWorld builds a finished investigation: a real git base commit, its manifest, a VERIFIED
// patch judged PROVEN with a certificate, and a GUILTY patch on another attempt.
func newPRWorld(t *testing.T) prWorld {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repos", "pay")
	if err := os.MkdirAll(filepath.Join(repo, "refund"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(baseFile)), []byte(baseText), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "c3")
	base := git(t, repo, "rev-parse", "HEAD")

	ctx := context.Background()
	files, err := patch.FromRepository(ctx, repo, base)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := patch.Apply(ctx, base, patch.Policy{Editable: []string{"refund/**"}}, files, edits, nil)
	if err != nil || len(applied.Violations) > 0 {
		t.Fatalf("apply: %v %v", err, applied.Violations)
	}

	pool := testdb.New(t)
	editsJSON, _ := json.Marshal(edits)
	manifest, _ := json.Marshal(map[string]any{"source": map[string]any{"repository": "pay", "commit_sha": base, "editable_paths": []string{"refund/**"}}})
	cert, _ := json.Marshal(map[string]any{
		"investigation_id": invID, "verdict": "PROVEN", "scope": certScope, "baseline_match": "MATCHED",
		"fidelity": "APPROXIMATE", "causal_confidence": "EXPERIMENTALLY_SUPPORTED", "contract_checks": map[string]any{"business_contract": "PASS"},
		"counts": map[string]any{"protected": 5}, "production_deployment": "not performed",
		"hashes":    map[string]any{"manifest": "sha256:" + strings.Repeat("a", 64), "patch": applied.PatchHash, "test_set": "sha256:" + strings.Repeat("b", 64)},
		"issued_at": "2026-11-30T18:47:11Z",
	})
	doc, _ := json.Marshal(map[string]any{"scope": certScope, "certificate": json.RawMessage(cert)})
	guiltyDoc := `{"scope":"GUILTY","certificate":{"verdict":"GUILTY","production_deployment":"not performed"}}`
	digest := "sha256:" + strings.Repeat("c", 64)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO projects (id, name) VALUES ($1, 'demo')`, []any{project.ProjectID}},
		{`INSERT INTO projects (id, name) VALUES ('prj_other', 'other')`, nil},
		{`INSERT INTO users (id, email, name, role) VALUES ('usr_admin', 'a@example.test', 'Admin', 'admin')`, nil},
		{`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_pay', $1, 'local', 'pay', 'repos/pay')`, []any{project.ProjectID}},
		{`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash)
		  VALUES ('svc_payment-service', $1, 'rep_pay', $2, 'go', '{}', 'sha256:x')`, []any{project.ProjectID, service}},
		{`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		  VALUES ('evt_1', $1, 'svc_payment-service', 'p', 's1', 'http_request_failed', 1, 'production', now(), '{}', $2)`, []any{project.ProjectID, digest}},
		{`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		  VALUES ('inc_1', $1, 'svc_payment-service', 'production', 'fp', 1, 'runtime.Error', 'high', now(), now())`, []any{project.ProjectID}},
		{`INSERT INTO investigations (id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash,
		  reproduction_status, replay_fidelity, candidate_verdict)
		  VALUES ($1, 'inc_1', 'usr_admin', 'COMPLETED', 'reproduce_and_repair', 'replay', 'evt_1', 'v3.1', 'k1', 'h1', 'MATCHED', 'APPROXIMATE', 'PROVEN')`, []any{invID}},
		{`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		  VALUES ('man_1', $1, 1, $2, $3, 'APPROXIMATE', '{}')`, []any{invID, manifest, digest}},
		{`INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, patch_hash, status, provenance)
		  VALUES ($1, $2, 1, $3, $4, $5, $6, 'VERIFIED', 'REPLAY')`, []any{guiltyID, invID, base, editsJSON, applied.TreeHash, applied.PatchHash}},
		{`INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, patch_hash, status, provenance)
		  VALUES ($1, $2, 2, $3, $4, $5, $6, 'VERIFIED', 'REPLAY')`, []any{patchID, invID, base, editsJSON, applied.TreeHash, applied.PatchHash}},
		{`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', '1', 'sha256:c', '[]')`, nil},
		{`INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		  VALUES ('ver_1', $1, $2, 1, 'GUILTY', 'pol_1', '{}', 'sha256:m', 'sha256:t', $3)`, []any{invID, guiltyID, guiltyDoc}},
		{`INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
		  VALUES ('ver_2', $1, $2, 2, 'PROVEN', 'pol_1', '{}', 'sha256:m', 'sha256:t', $3)`, []any{invID, patchID, doc}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("seed: %v\n%s", err, q.sql)
		}
	}
	reg := project.Registration{Service: service}
	reg.Repository.Name, reg.Repository.LocalPath = "pay", "repos/pay"
	svc := &github.PullRequests{
		Pool: pool, RepoRoot: root, Regs: []project.Registration{reg},
		Now: func() time.Time { return prNow },
	}
	return prWorld{pool: pool, svc: svc, base: base, treeHash: applied.TreeHash, patched: strings.Replace(baseText, "return 422", "return 409", 1)}
}

func admin(grant bool) auth.Principal {
	return auth.Principal{TokenID: "tok_a", ProjectID: project.ProjectID, UserID: "usr_admin", Kind: auth.KindAdmin, Role: auth.RoleAdmin, CanCreatePR: grant}
}

func (w prWorld) written(t *testing.T) (audit, ledger, prs int) {
	t.Helper()
	return count(t, w.pool, `SELECT count(*) FROM audit_events WHERE action LIKE 'pull_request.%'`),
		count(t, w.pool, `SELECT count(*) FROM evidence_ledger WHERE source = 'pull_request'`),
		count(t, w.pool, `SELECT count(*) FROM pull_requests`)
}

func (w prWorld) wantNothingWritten(t *testing.T) {
	t.Helper()
	if a, l, p := w.written(t); a+l+p != 0 {
		t.Fatalf("a refused request wrote audit %d, ledger %d, pull_requests %d", a, l, p)
	}
}

// §18.2: Create GitHub PR is "No" for viewers and "with explicit permission" for developers and
// admins. auth.Can decides; the service must refuse before reading or writing anything.
func TestPullRequest_Permission(t *testing.T) {
	w := newPRWorld(t)
	ctx := context.Background()
	refused := []struct {
		name string
		p    auth.Principal
	}{
		{"no principal", auth.Principal{}},
		{"viewer", auth.Principal{ProjectID: project.ProjectID, UserID: "u", Kind: auth.KindAdmin, Role: auth.RoleViewer, CanCreatePR: true}},
		{"developer without the grant", auth.Principal{ProjectID: project.ProjectID, UserID: "u", Kind: auth.KindAdmin, Role: auth.RoleDeveloper}},
		{"admin without the grant", admin(false)},
		{"guest, even with the flag set", auth.Principal{ProjectID: project.ProjectID, UserID: "u", Kind: auth.KindGuest, Role: auth.RoleAdmin, CanCreatePR: true}},
		{"ingest token", auth.Principal{ProjectID: project.ProjectID, Kind: auth.KindIngest, CanCreatePR: true}},
	}
	for _, tc := range refused {
		t.Run(tc.name+" is refused", func(t *testing.T) {
			_, err := w.svc.Request(ctx, tc.p, patchID, true)
			if !errors.Is(err, github.ErrForbidden) {
				t.Fatalf("err = %v, want ErrForbidden", err)
			}
		})
	}
	w.wantNothingWritten(t)
	allowed := []auth.Principal{
		admin(true),
		{TokenID: "tok_d", ProjectID: project.ProjectID, UserID: "usr_dev", Kind: auth.KindAdmin, Role: auth.RoleDeveloper, CanCreatePR: true},
	}
	for _, p := range allowed {
		if _, err := w.svc.Request(ctx, p, patchID, true); err != nil {
			t.Fatalf("%s with the grant: %v", p.Role, err)
		}
	}
}

func TestPullRequest_DryRunPlan(t *testing.T) {
	w := newPRWorld(t)
	plan, err := w.svc.Request(context.Background(), admin(true), patchID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.DryRun || plan.Sent || plan.URL != nil || plan.Number != nil || plan.Repository != nil {
		t.Fatalf("a dry run must send nothing: %+v", plan)
	}
	if plan.PatchID != patchID || plan.InvestigationID != invID || plan.BaseCommit != w.base || plan.BaseBranch != "main" {
		t.Fatalf("plan ids: %+v", plan)
	}
	if plan.Branch != "timemachine/"+patchID {
		t.Errorf("branch = %q", plan.Branch)
	}
	if plan.Commit.TreeHash != w.treeHash || len(plan.Commit.Files) != 1 {
		t.Fatalf("commit = %+v, want tree %s and 1 file", plan.Commit, w.treeHash)
	}
	f := plan.Commit.Files[0]
	sum := sha256.Sum256([]byte(w.patched))
	if f.Path != baseFile || f.Content != w.patched || f.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("file = %+v, want the patched content", f)
	}
	for _, want := range []string{"PROVEN", certScope, "sha256:" + strings.Repeat("a", 64), "sha256:" + strings.Repeat("b", 64),
		"Not deployed to production", invID, w.base, w.treeHash, "Time Machine never merges"} {
		if !strings.Contains(plan.Body, want) {
			t.Errorf("PR body does not contain %q:\n%s", want, plan.Body)
		}
	}
	if !strings.Contains(plan.Commit.Message, invID) || plan.Title == "" {
		t.Errorf("commit message %q, title %q", plan.Commit.Message, plan.Title)
	}
	if plan.Approval.ApprovedBy != "usr_admin" || !plan.Approval.ApprovedAt.Equal(prNow) || plan.Approval.AuditEventID == "" || plan.Approval.LedgerEntry == "" {
		t.Fatalf("approval = %+v", plan.Approval)
	}
	// Who approved what is recorded: an audit event, a ledger entry with the body's digest, a row.
	bodySum := sha256.Sum256([]byte(plan.Body))
	if n := count(t, w.pool, `SELECT count(*) FROM audit_events WHERE id = $1 AND actor_id = 'usr_admin' AND action = 'pull_request.dry_run'
		AND resource_type = 'patch' AND resource_id = $2 AND project_id = $3`, plan.Approval.AuditEventID, patchID, project.ProjectID); n != 1 {
		t.Errorf("audit event rows = %d", n)
	}
	if n := count(t, w.pool, `SELECT count(*) FROM evidence_ledger WHERE investigation_id = $1 AND entry_key = $2 AND source = 'pull_request'
		AND result = 'INFO' AND digest = $3 AND observed LIKE '%usr_admin%'`, invID, plan.Approval.LedgerEntry, "sha256:"+hex.EncodeToString(bodySum[:])); n != 1 {
		t.Errorf("ledger rows = %d", n)
	}
	// The entry joins the hash chain like every other entry (P2-28).
	if v, err := ledger.Verify(context.Background(), w.pool, nil, project.ProjectID, invID); err != nil || v.Status != ledger.StatusValid || v.Chained < 1 || v.Legacy != 0 {
		t.Errorf("the pull-request entry does not chain: %+v, %v", v, err)
	}
	if n := count(t, w.pool, `SELECT count(*) FROM pull_requests WHERE id = $1 AND status = 'DRY_RUN' AND dry_run AND body_sha256 = $2`,
		plan.ID, hex.EncodeToString(bodySum[:])); n != 1 {
		t.Errorf("pull_requests rows = %d", n)
	}
	// The same request gives the same branch, commit and body.
	again, err := w.svc.Request(context.Background(), admin(true), patchID, true)
	if err != nil || again.Body != plan.Body || again.Branch != plan.Branch || again.Commit.Message != plan.Commit.Message {
		t.Fatalf("second dry run differs: %v", err)
	}
}

func TestPullRequest_RefusedWithoutWriting(t *testing.T) {
	ctx := context.Background()
	t.Run("unknown patch", func(t *testing.T) {
		w := newPRWorld(t)
		if _, err := w.svc.Request(ctx, admin(true), "pat_nope", true); !errors.Is(err, github.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("patch of another project", func(t *testing.T) {
		w := newPRWorld(t)
		other := admin(true)
		other.ProjectID = "prj_other"
		if _, err := w.svc.Request(ctx, other, patchID, true); !errors.Is(err, github.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("a GUILTY patch", func(t *testing.T) {
		w := newPRWorld(t)
		if _, err := w.svc.Request(ctx, admin(true), guiltyID, true); !errors.Is(err, github.ErrNotProven) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("a patch with no verdict", func(t *testing.T) {
		w := newPRWorld(t)
		if _, err := w.pool.Exec(ctx, `INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, status, provenance)
			VALUES ('pat_3', $1, 3, $2, '[]', 'APPLIED', 'REPLAY')`, invID, w.base); err != nil {
			t.Fatal(err)
		}
		if _, err := w.svc.Request(ctx, admin(true), "pat_3", true); !errors.Is(err, github.ErrNotProven) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("PROVEN without a certificate", func(t *testing.T) {
		w := newPRWorld(t)
		// verdicts are immutable (trigger), so build the case on a fresh attempt row.
		if _, err := w.pool.Exec(ctx, `INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, status, provenance)
			VALUES ('pat_3', $1, 3, $2, $3, $4, 'VERIFIED', 'REPLAY')`, invID, w.base, `[{"path":"refund/service.go","search":"return 422","replace":"return 409"}]`, w.treeHash); err != nil {
			t.Fatal(err)
		}
		if _, err := w.pool.Exec(ctx, `INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
			VALUES ('ver_3', $1, 'pat_3', 3, 'PROVEN', 'pol_1', '{}', 'sha256:m', 'sha256:t', '{"scope":"PROVEN"}')`, invID); err != nil {
			t.Fatal(err)
		}
		if _, err := w.svc.Request(ctx, admin(true), "pat_3", true); !errors.Is(err, github.ErrNotProven) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("stored tree hash does not match the re-applied patch", func(t *testing.T) {
		w := newPRWorld(t)
		if _, err := w.pool.Exec(ctx, `UPDATE patches SET tree_hash = 'sha256:tampered' WHERE id = $1`, patchID); err != nil {
			t.Fatal(err)
		}
		if _, err := w.svc.Request(ctx, admin(true), patchID, true); !errors.Is(err, github.ErrPatchMismatch) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
	t.Run("a real send with no GitHub configuration", func(t *testing.T) {
		w := newPRWorld(t)
		if _, err := w.svc.Request(ctx, admin(true), patchID, false); !errors.Is(err, github.ErrNotConfigured) {
			t.Fatalf("err = %v", err)
		}
		w.wantNothingWritten(t)
	})
}

// fakeGitHub records every request and answers like the REST API's git data and pulls endpoints.
type fakeGitHub struct {
	mu       sync.Mutex
	requests []string
	blobs    map[string]string
	failPull bool
	srv      *httptest.Server
}

func newFakeGitHub(t *testing.T, base string) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{blobs: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer gh-test-token" || r.Header.Get("X-GitHub-Api-Version") == "" {
			rw.WriteHeader(401)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		reply := func(status int, v any) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(status)
			_ = json.NewEncoder(rw).Encode(v)
		}
		p := strings.TrimPrefix(r.URL.Path, "/repos/acme/payments")
		switch {
		case r.Method == "GET" && p == "/git/commits/"+base:
			reply(200, map[string]any{"sha": base, "tree": map[string]any{"sha": "basetree"}})
		case r.Method == "POST" && p == "/git/blobs":
			raw, _ := base64.StdEncoding.DecodeString(in["content"].(string))
			f.blobs["blob1"] = string(raw)
			reply(201, map[string]any{"sha": "blob1"})
		case r.Method == "POST" && p == "/git/trees":
			reply(201, map[string]any{"sha": "newtree"})
		case r.Method == "POST" && p == "/git/commits":
			reply(201, map[string]any{"sha": "newcommit"})
		case r.Method == "POST" && p == "/git/refs":
			reply(201, map[string]any{"ref": in["ref"]})
		case r.Method == "POST" && p == "/pulls":
			if f.failPull {
				reply(422, map[string]any{"message": "Validation Failed"})
				return
			}
			reply(201, map[string]any{"number": 17, "html_url": "https://github.example/acme/payments/pull/17"})
		default:
			reply(404, map[string]any{"message": "Not Found"})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func configure(w prWorld, f *fakeGitHub) {
	w.svc.Repository, w.svc.Token = "acme/payments", "gh-test-token"
	w.svc.Client = &github.Client{BaseURL: f.srv.URL, HTTP: f.srv.Client()}
}

func TestPullRequest_DryRunNeverContactsGitHub(t *testing.T) {
	w := newPRWorld(t)
	f := newFakeGitHub(t, w.base)
	configure(w, f)
	plan, err := w.svc.Request(context.Background(), admin(true), patchID, true)
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("a dry run contacted GitHub: %v", calls)
	}
	if plan.Repository == nil || *plan.Repository != "acme/payments" || plan.Sent {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPullRequest_RealSendAgainstAFakeGitHub(t *testing.T) {
	w := newPRWorld(t)
	f := newFakeGitHub(t, w.base)
	configure(w, f)
	ctx := context.Background()
	plan, err := w.svc.Request(ctx, admin(true), patchID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Sent || plan.DryRun || plan.Number == nil || *plan.Number != 17 || plan.URL == nil {
		t.Fatalf("plan = %+v", plan)
	}
	want := []string{"GET /repos/acme/payments/git/commits/" + w.base, "POST /repos/acme/payments/git/blobs",
		"POST /repos/acme/payments/git/trees", "POST /repos/acme/payments/git/commits", "POST /repos/acme/payments/git/refs", "POST /repos/acme/payments/pulls"}
	if got := f.calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("GitHub calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if f.blobs["blob1"] != w.patched {
		t.Errorf("blob sent = %q, want the patched file", f.blobs["blob1"])
	}
	if n := count(t, w.pool, `SELECT count(*) FROM pull_requests WHERE status = 'SENT' AND number = 17 AND NOT dry_run`); n != 1 {
		t.Errorf("SENT rows = %d", n)
	}
	if n := count(t, w.pool, `SELECT count(*) FROM audit_events WHERE action = 'pull_request.send'`); n != 1 {
		t.Errorf("send audit rows = %d", n)
	}
	// One real pull request per patch.
	if _, err := w.svc.Request(ctx, admin(true), patchID, false); !errors.Is(err, github.ErrAlreadySent) {
		t.Fatalf("second real send: err = %v, want ErrAlreadySent", err)
	}
	if _, err := w.svc.Request(ctx, admin(true), patchID, true); err != nil {
		t.Fatalf("a dry run after the send: %v", err)
	}
}

func TestPullRequest_GitHubFailureIsRecordedAndNotClaimedAsSent(t *testing.T) {
	w := newPRWorld(t)
	f := newFakeGitHub(t, w.base)
	f.failPull = true
	configure(w, f)
	ctx := context.Background()
	if _, err := w.svc.Request(ctx, admin(true), patchID, false); !errors.Is(err, github.ErrGitHub) {
		t.Fatalf("err = %v, want ErrGitHub", err)
	}
	if n := count(t, w.pool, `SELECT count(*) FROM pull_requests WHERE status = 'FAILED' AND error LIKE '%422%'`); n != 1 {
		t.Errorf("FAILED rows = %d", n)
	}
	if n := count(t, w.pool, `SELECT count(*) FROM pull_requests WHERE status IN ('SENDING', 'SENT')`); n != 0 {
		t.Errorf("a failed send left %d SENDING or SENT rows", n)
	}
	// A failed send does not block a later attempt.
	f.failPull = false
	if plan, err := w.svc.Request(ctx, admin(true), patchID, false); err != nil || !plan.Sent {
		t.Fatalf("retry after failure: %+v %v", plan, err)
	}
}
