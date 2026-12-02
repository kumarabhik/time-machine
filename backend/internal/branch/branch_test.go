package branch_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/branch"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/testdb"
)

const (
	failingSHA = "13503ddd5ed2a448ec495779557c4db7c620e62f"
	otherSHA   = "f7f87e9402521c19d7f340bf946f9e32b740cef5"
)

func commitReq(label, sha string) branch.Request {
	return branch.Request{Kind: branch.KindCommit, Label: label, CommitSHA: sha}
}

func overrideReq(label, raw string) branch.Request {
	return branch.Request{Kind: branch.KindRequestOverride, Label: label, RequestOverride: json.RawMessage(raw)}
}

// §24.2: one factor per branch, and the same delta is the same branch whatever it is called.
func TestDeltaHashIgnoresLabelAndKeyOrder(t *testing.T) {
	a, err := branch.Prepare(commitReq("previous", otherSHA), failingSHA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := branch.Prepare(commitReq("a different label", otherSHA), failingSHA)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash != b.Hash {
		t.Fatalf("the label changed the hash: %s vs %s", a.Hash, b.Hash)
	}
	c, _ := branch.Prepare(commitReq("previous", failingSHA[:39]+"0"), failingSHA)
	if c.Hash == a.Hash {
		t.Fatal("another commit gave the same hash")
	}
	o1, err := branch.Prepare(overrideReq("x", `{"body":{"installments":1,"amount":5},"path":"/api/payments"}`), failingSHA)
	if err != nil {
		t.Fatal(err)
	}
	o2, err := branch.Prepare(overrideReq("y", `{"path":"/api/payments","body":{"amount":5,"installments":1}}`), failingSHA)
	if err != nil {
		t.Fatal(err)
	}
	if o1.Hash != o2.Hash {
		t.Fatalf("key order changed the hash: %s vs %s", o1.Hash, o2.Hash)
	}
	if !strings.HasPrefix(a.Hash, "sha256:") || len(a.Hash) != len("sha256:")+64 {
		t.Fatalf("hash %q", a.Hash)
	}
	if len(a.Assumptions) == 0 || len(o1.Assumptions) == 0 {
		t.Fatal("a branch must state its assumptions (§24.2)")
	}
}

// Invalid requests are refused before anything is stored.
func TestPrepareRefusesInvalidRequests(t *testing.T) {
	long := strings.Repeat("x", 81)
	cases := map[string]branch.Request{
		"unknown kind":                {Kind: "CONFIG", Label: "x"},
		"empty label":                 commitReq("", otherSHA),
		"label over 80":               commitReq(long, otherSHA),
		"commit without sha":          {Kind: branch.KindCommit, Label: "x"},
		"commit with short sha":       commitReq("x", "f7f87e9"),
		"commit with uppercase sha":   commitReq("x", strings.ToUpper(otherSHA)),
		"commit with an override":     {Kind: branch.KindCommit, Label: "x", CommitSHA: otherSHA, RequestOverride: json.RawMessage(`{"path":"/a"}`)},
		"the failing commit itself":   commitReq("x", failingSHA),
		"override with a commit":      {Kind: branch.KindRequestOverride, Label: "x", CommitSHA: otherSHA, RequestOverride: json.RawMessage(`{"path":"/a"}`)},
		"override missing":            {Kind: branch.KindRequestOverride, Label: "x"},
		"override changes nothing":    overrideReq("x", `{}`),
		"override with unknown field": overrideReq("x", `{"path":"/a","method":"GET"}`),
		"override path not absolute":  overrideReq("x", `{"path":"a"}`),
	}
	for name, req := range cases {
		if _, err := branch.Prepare(req, failingSHA); !errors.Is(err, branch.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// The comparison is the strict signature against the incident's, decided from trusted
// observations only (§33.4, §33.16); anything unclear is NOT_RUN, never a claim.
func TestCompare(t *testing.T) {
	expected := replay.Signature{
		CommitSHA: failingSHA, OutcomeClass: replay.OutcomeHTTP500Recovered, ErrorType: "runtime.Error: integer divide by zero",
		AppFrames: []string{"payment.Charge"}, Location: replay.Location{File: "payment.go", Line: 41}, Operation: "POST /api/payments",
	}
	same := expected
	gone := replay.Signature{CommitSHA: failingSHA, OutcomeClass: "HTTP_422", Operation: "POST /api/payments"}
	other := expected
	other.ErrorType = "runtime.Error: invalid memory address or nil pointer dereference"
	otherClass := expected
	otherClass.OutcomeClass = replay.OutcomeTimeout
	noStack := expected
	noStack.AppFrames = nil

	cases := []struct {
		name       string
		observed   replay.Signature
		incomplete string
		want       branch.Comparison
	}{
		{"the same failure", same, "", branch.SameFailure},
		{"the failure is gone", gone, "", branch.FailureGone},
		{"another error type", other, "", branch.DifferentFailure},
		{"another crash class", otherClass, "", branch.DifferentFailure},
		{"stack evidence missing", noStack, "", branch.NotRun},
		{"nothing observed", replay.Signature{}, "", branch.NotRun},
		{"scenario incomplete, even with a matching signature", same, "step 2: variable not saved", branch.NotRun},
	}
	for _, c := range cases {
		got, reason := branch.Compare(expected, c.observed, c.incomplete)
		if got != c.want || reason == "" {
			t.Errorf("%s: got %s (%q), want %s with a reason", c.name, got, reason, c.want)
		}
	}
}

func seed(t *testing.T, status string, manifest bool) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	stmts := []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', '` + status + `', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`,
	}
	if manifest {
		stmts = append(stmts, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
			VALUES ('man_1', 'inv_1', 1, '{"source":{"commit_sha":"`+failingSHA+`"}}', 'sha256:`+strings.Repeat("a", 64)+`', 'APPROXIMATE', '{}')`)
	}
	for _, s := range stmts {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s[:50], err)
		}
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, q string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateStoresTheBranchAndQueuesOneJob(t *testing.T) {
	pool := seed(t, "COMPLETED", true)
	svc := &branch.Service{Pool: pool}
	b, created, err := svc.Create(context.Background(), "prj_1", "inv_1", commitReq("previous commit", otherSHA))
	if err != nil || !created {
		t.Fatalf("created %v, err %v", created, err)
	}
	if !strings.HasPrefix(b.ID, "br_") || b.InvestigationID != "inv_1" || b.Parent != "baseline" || b.Kind != branch.KindCommit ||
		b.Status != branch.Queued || b.Fidelity != "APPROXIMATE" || b.Result != nil || b.Label != "previous commit" {
		t.Fatalf("branch %+v", b)
	}
	var d map[string]string
	if err := json.Unmarshal(b.Delta, &d); err != nil || d["commit_sha"] != otherSHA {
		t.Fatalf("delta %s (%v)", b.Delta, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'branch' AND status = 'QUEUED' AND payload->>'branch_id' = '`+b.ID+`'`); n != 1 {
		t.Fatalf("branch jobs = %d, want 1", n)
	}
	// The manifest the branch departs from is the one it was created against.
	var parent string
	_ = pool.QueryRow(context.Background(), `SELECT parent_manifest_id FROM branches WHERE id = $1`, b.ID).Scan(&parent)
	if parent != "man_1" {
		t.Fatalf("parent manifest %q", parent)
	}
}

// Asking for the same delta twice returns the existing branch and queues nothing new.
func TestCreateSameDeltaTwiceIsIdempotent(t *testing.T) {
	pool := seed(t, "ANALYZING", true)
	svc := &branch.Service{Pool: pool}
	ctx := context.Background()
	first, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("one", otherSHA))
	if err != nil {
		t.Fatal(err)
	}
	again, created, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("two", otherSHA))
	if err != nil || created || again.ID != first.ID || again.Label != "one" {
		t.Fatalf("again %+v created %v err %v", again, created, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM branches`); n != 1 {
		t.Fatalf("branches = %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'branch'`); n != 1 {
		t.Fatalf("jobs = %d", n)
	}
}

// At most five branches per investigation, also when they are requested at the same moment.
func TestCreateStopsAtFiveBranches(t *testing.T) {
	pool := seed(t, "COMPLETED", true)
	svc := &branch.Service{Pool: pool}
	ctx := context.Background()
	for i := 0; i < branch.MaxPerInvestigation; i++ {
		sha := failingSHA[:39] + string("123456789"[i])
		if _, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("c", sha)); err != nil {
			t.Fatalf("branch %d: %v", i, err)
		}
	}
	if _, _, err := svc.Create(ctx, "prj_1", "inv_1", overrideReq("sixth", `{"path":"/x"}`)); !errors.Is(err, branch.ErrLimit) {
		t.Fatalf("sixth: err = %v, want ErrLimit", err)
	}
	// An existing delta is still answered when the limit is reached.
	if _, created, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("c", failingSHA[:39]+"1")); err != nil || created {
		t.Fatalf("existing delta at the limit: created %v err %v", created, err)
	}
}

func TestCreateConcurrentRequestsNeverPassTheLimit(t *testing.T) {
	pool := seed(t, "COMPLETED", true)
	svc := &branch.Service{Pool: pool}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, _ = svc.Create(context.Background(), "prj_1", "inv_1", overrideReq("o", `{"path":"/p`+string(rune('a'+i))+`"}`))
		}(i)
	}
	wg.Wait()
	if n := count(t, pool, `SELECT count(*) FROM branches`); n != branch.MaxPerInvestigation {
		t.Fatalf("branches = %d, want %d", n, branch.MaxPerInvestigation)
	}
	if n := count(t, pool, `SELECT count(*) FROM jobs WHERE job_type = 'branch'`); n != branch.MaxPerInvestigation {
		t.Fatalf("jobs = %d", n)
	}
}

func TestCreateRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("another project sees nothing", func(t *testing.T) {
		pool := seed(t, "COMPLETED", true)
		svc := &branch.Service{Pool: pool}
		if _, _, err := svc.Create(ctx, "prj_2", "inv_1", commitReq("x", otherSHA)); !errors.Is(err, branch.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if _, err := svc.List(ctx, "prj_2", "inv_1"); !errors.Is(err, branch.ErrNotFound) {
			t.Fatalf("list err = %v", err)
		}
	})
	t.Run("unknown investigation", func(t *testing.T) {
		svc := &branch.Service{Pool: seed(t, "COMPLETED", true)}
		if _, _, err := svc.Create(ctx, "prj_1", "inv_nope", commitReq("x", otherSHA)); !errors.Is(err, branch.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no manifest yet", func(t *testing.T) {
		svc := &branch.Service{Pool: seed(t, "COMPLETED", false)}
		if _, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("x", otherSHA)); !errors.Is(err, branch.ErrNotReady) {
			t.Fatalf("err = %v", err)
		}
	})
	for _, st := range []string{"QUEUED", "BUILDING_MANIFEST", "REPRODUCING", "CANCELLING", "CANCELLED", "FAILED", "INCONCLUSIVE"} {
		st := st
		t.Run("investigation "+st, func(t *testing.T) {
			pool := seed(t, st, true)
			svc := &branch.Service{Pool: pool}
			if _, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("x", otherSHA)); !errors.Is(err, branch.ErrNotReady) {
				t.Fatalf("err = %v, want ErrNotReady", err)
			}
			if n := count(t, pool, `SELECT count(*) FROM branches`); n != 0 {
				t.Fatalf("a refused request stored %d branches", n)
			}
		})
	}
	t.Run("invalid request", func(t *testing.T) {
		svc := &branch.Service{Pool: seed(t, "COMPLETED", true)}
		if _, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("", otherSHA)); !errors.Is(err, branch.ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestListIsOldestFirst(t *testing.T) {
	pool := seed(t, "COMPLETED", true)
	svc := &branch.Service{Pool: pool}
	ctx := context.Background()
	if items, err := svc.List(ctx, "prj_1", "inv_1"); err != nil || len(items) != 0 {
		t.Fatalf("empty list: %v %v", items, err)
	}
	a, _, _ := svc.Create(ctx, "prj_1", "inv_1", commitReq("first", otherSHA))
	b, _, _ := svc.Create(ctx, "prj_1", "inv_1", overrideReq("second", `{"path":"/x"}`))
	items, err := svc.List(ctx, "prj_1", "inv_1")
	if err != nil || len(items) != 2 || items[0].ID != a.ID || items[1].ID != b.ID {
		t.Fatalf("items %+v err %v", items, err)
	}
}

// The branch row keeps QUEUED until the replay's result is written (every write is fenced by the
// job's lease), so what a caller sees is derived from the job: running while it runs, failed when
// it ran out of attempts.
func TestListShowsRunningAndFailedFromTheJob(t *testing.T) {
	pool := seed(t, "ANALYZING", true)
	svc := &branch.Service{Pool: pool}
	ctx := context.Background()
	b, _, err := svc.Create(ctx, "prj_1", "inv_1", commitReq("c", otherSHA))
	if err != nil {
		t.Fatal(err)
	}
	for job, want := range map[string]branch.Status{"QUEUED": branch.Queued, "RUNNING": branch.Running, "FAILED": branch.Failed, "CANCELLED": branch.Failed} {
		if _, err := pool.Exec(ctx, `UPDATE jobs SET status = $1 WHERE job_type = 'branch'`, job); err != nil {
			t.Fatal(err)
		}
		items, err := svc.List(ctx, "prj_1", "inv_1")
		if err != nil || len(items) != 1 || items[0].ID != b.ID || items[0].Status != want {
			t.Errorf("job %s: branch %+v, want status %s (err %v)", job, items, want, err)
		}
	}
	// A recorded result is never overridden by the job's status.
	if _, err := pool.Exec(ctx, `UPDATE branches SET status = 'COMPLETED', result = '{"comparison":"FAILURE_GONE","reason":"r"}' WHERE id = $1`, b.ID); err != nil {
		t.Fatal(err)
	}
	if items, _ := svc.List(ctx, "prj_1", "inv_1"); items[0].Status != branch.Completed || items[0].Result.Comparison != branch.FailureGone {
		t.Errorf("completed branch shown as %+v", items[0])
	}
}

// The database itself refuses a duplicate delta and an unknown status.
func TestSchemaConstraints(t *testing.T) {
	pool := seed(t, "COMPLETED", true)
	ctx := context.Background()
	ins := `INSERT INTO branches (id, investigation_id, parent_manifest_id, kind, label, delta, delta_hash, status, fidelity)
		VALUES ($1, 'inv_1', 'man_1', 'COMMIT', 'l', '{}', $2, $3, 'HIGH')`
	h := "sha256:" + strings.Repeat("b", 64)
	if _, err := pool.Exec(ctx, ins, "br_1", h, "QUEUED"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, ins, "br_2", h, "QUEUED"); err == nil {
		t.Error("a second branch with the same delta hash was accepted")
	}
	if _, err := pool.Exec(ctx, ins, "br_3", "sha256:"+strings.Repeat("c", 64), "DONE"); err == nil {
		t.Error("an unknown status was accepted")
	}
	// Sandbox runs of a branch have their own run type.
	if _, err := pool.Exec(ctx, `INSERT INTO sandbox_runs (id, manifest_id, run_type, status) VALUES ('run_br', 'man_1', 'BRANCH', 'COMPLETED')`); err != nil {
		t.Errorf("run_type BRANCH: %v", err)
	}
}
