package bisect

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/testdb"
)

// fixture is a database with one finished investigation inv_1 of service "svc" in project prj_1,
// whose manifest names bad (and prev as the previous commit), and a synthetic repository.
type fixture struct {
	pool *pgxpool.Pool
	root string
	h    *history
	regs []project.Registration
}

type seedOpts struct {
	status  string // default COMPLETED
	repro   string // default MATCHED
	j07Pass bool   // a J07 event says the previous commit passes
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	root := t.TempDir()
	h := newHistoryAt(t, filepath.Join(root, "repo"))
	var reg project.Registration
	reg.Service = "svc"
	reg.Repository.LocalPath = "repo"
	reg.Database.MigrationsDir = "migrations"
	return &fixture{pool: pool, root: root, h: h, regs: []project.Registration{reg}}
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql[:min(len(sql), 60)], err)
	}
}

// expected is the incident's strict signature at commit bad.
func expected(bad string) replay.Signature {
	return replay.Signature{CommitSHA: bad, OutcomeClass: "HTTP_500_RECOVERED", ErrorType: "runtime.Error: integer divide by zero",
		AppFrames: []string{"payment.CalculateInstallment"}, Location: replay.Location{File: "payment/installment.go", Line: 12},
		Operation: "POST /api/payments"}
}

func (f *fixture) seed(t *testing.T, bad, prev string, o seedOpts) {
	t.Helper()
	if o.status == "" {
		o.status = "COMPLETED"
	}
	if o.repro == "" {
		o.repro = "MATCHED"
	}
	f.exec(t, `INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`)
	f.exec(t, `INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`)
	f.exec(t, `INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`)
	f.exec(t, `INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'svc', 'go', '{}', 'h')`)
	f.exec(t, `INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`)
	f.exec(t, `INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`)
	f.exec(t, `INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash, status, reproduction_status)
		VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h', $1, $2)`, o.status, o.repro)
	var m manifest.Manifest
	m.Source.CommitSHA, m.Source.PreviousCommitSHA = bad, prev
	m.ExpectedFailure.StrictSignature = expected(bad)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_1', 'inv_1', 1, $1, $2, 'APPROXIMATE', '{}')`, b, storage.Digest(b))
	if o.j07Pass {
		f.exec(t, `INSERT INTO investigation_events (id, investigation_id, sequence, event_type, payload)
			VALUES ('ev_j07', 'inv_1', 1, 'replay_result', jsonb_build_object('run_type', 'PREVIOUS_COMMIT', 'commit', $1::text, 'result', 'PREVIOUS_COMMIT_PASSES'))`, prev)
	}
}

func (f *fixture) service() *Service {
	return &Service{Pool: f.pool, RepoRoot: f.root, Regs: f.regs}
}

func (f *fixture) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStartQueuesTheFirstStep(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(4)
	f.seed(t, c[3], c[2], seedOpts{})
	v, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0]})
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != StatusRunning || v.GoodCommit != c[0] || v.BadCommit != c[3] || v.RangeSize != 4 || v.Repeats != DefaultRepeats ||
		len(v.Steps) != 0 || len(v.Candidates) != 0 || len(v.Assumptions) < 4 || v.ID == "" {
		t.Fatalf("%+v", v)
	}
	var payload string
	if err := f.pool.QueryRow(context.Background(), `SELECT payload::text FROM jobs WHERE job_type = 'bisect' AND investigation_id = 'inv_1'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"step": 1`) || !strings.Contains(payload, v.ID) {
		t.Fatalf("payload %s", payload)
	}
	got, err := f.service().Get(context.Background(), "prj_1", "inv_1")
	if err != nil || got.ID != v.ID || got.Status != StatusRunning {
		t.Fatalf("get %+v %v", got, err)
	}
}

// Without a good commit, the previous commit is used only when J07 observed it passing.
func TestStartDefaultsToThePreviousCommitJ07Passed(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	f.seed(t, c[2], c[1], seedOpts{j07Pass: true})
	v, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1"})
	if err != nil || v.GoodCommit != c[1] || v.RangeSize != 2 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestStartRefusals(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		opts seedOpts
		req  func(c []string) StartRequest
		want error
	}{
		{"no good commit and no J07 pass", seedOpts{}, func(c []string) StartRequest { return StartRequest{} }, ErrGoodRequired},
		{"unknown investigation", seedOpts{}, func(c []string) StartRequest { return StartRequest{InvestigationID: "inv_x", GoodCommit: c[0]} }, ErrNotFound},
		{"another project's investigation", seedOpts{}, func(c []string) StartRequest { return StartRequest{ProjectID: "prj_2", GoodCommit: c[0]} }, ErrNotFound},
		{"still running", seedOpts{status: "ANALYZING"}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0]} }, ErrActive},
		{"cancelling", seedOpts{status: "CANCELLING"}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0]} }, ErrActive},
		{"baseline mismatched", seedOpts{repro: "MISMATCHED"}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0]} }, ErrNotMatched},
		{"baseline ambiguous", seedOpts{repro: "AMBIGUOUS"}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0]} }, ErrNotMatched},
		{"good commit is the incident commit", seedOpts{}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[3]} }, ErrNotOnHistory},
		{"good commit unknown", seedOpts{}, func(c []string) StartRequest { return StartRequest{GoodCommit: strings.Repeat("b", 40)} }, ErrNotOnHistory},
		{"good commit malformed", seedOpts{}, func(c []string) StartRequest { return StartRequest{GoodCommit: "abc"} }, ErrBadCommit},
		{"repeats -1", seedOpts{}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0], Repeats: -1} }, ErrInvalid},
		{"repeats 4", seedOpts{}, func(c []string) StartRequest { return StartRequest{GoodCommit: c[0], Repeats: MaxRepeats + 1} }, ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.h.linear(4)
			f.seed(t, c[3], c[2], tc.opts)
			r := tc.req(c)
			if r.ProjectID == "" {
				r.ProjectID = "prj_1"
			}
			if r.InvestigationID == "" {
				r.InvestigationID = "inv_1"
			}
			r.RequestedBy = "usr_1"
			if _, err := f.service().Start(ctx, r); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if n := f.count(t, `SELECT count(*) FROM bisects`) + f.count(t, `SELECT count(*) FROM jobs`); n != 0 {
				t.Fatalf("a refusal wrote %d rows", n)
			}
		})
	}
}

// A good commit whose migrations differ from the incident's cannot be replayed on its fixture.
func TestStartRefusesAGoodCommitWithOtherMigrations(t *testing.T) {
	f := newFixture(t)
	old := f.h.commit(map[string]string{"migrations/001.sql": "CREATE TABLE t (id int);", "app.go": "a"})
	bad := f.h.commit(map[string]string{"migrations/002.sql": "ALTER TABLE t ADD c int;", "app.go": "b"})
	f.seed(t, bad, old, seedOpts{})
	_, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: old})
	if !errors.Is(err, ErrGoodIncompatible) {
		t.Fatalf("%v", err)
	}
}

func TestStartRepeatsBounds(t *testing.T) {
	for _, tc := range []struct{ in, want int }{{0, DefaultRepeats}, {1, 1}, {MaxRepeats, MaxRepeats}} {
		f := newFixture(t)
		c := f.h.linear(3)
		f.seed(t, c[2], c[1], seedOpts{})
		v, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0], Repeats: tc.in})
		if err != nil || v.Repeats != tc.want {
			t.Fatalf("repeats %d: %+v %v", tc.in, v, err)
		}
	}
}

// One bisect per investigation, even when many requests race.
func TestStartOncePerInvestigation(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(4)
	f.seed(t, c[3], c[2], seedOpts{})
	s := f.service()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0]})
		}()
	}
	wg.Wait()
	ok, exists := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrExists):
			exists++
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if ok != 1 || exists != 7 {
		t.Fatalf("ok %d exists %d", ok, exists)
	}
	if n := f.count(t, `SELECT count(*) FROM jobs WHERE job_type = 'bisect'`); n != 1 {
		t.Fatalf("%d jobs", n)
	}
}

func TestGetScopesToTheProject(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	f.seed(t, c[2], c[1], seedOpts{})
	ctx := context.Background()
	if _, err := f.service().Get(ctx, "prj_1", "inv_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no bisect yet: %v", err)
	}
	if _, err := f.service().Start(ctx, StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service().Get(ctx, "prj_2", "inv_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
}
