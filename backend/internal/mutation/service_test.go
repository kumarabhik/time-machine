package mutation_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/mutation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/testdb"
)

// seed gives inv_1 (project prj_1) a latest verdict and an applied patch for it.
func seed(t *testing.T, verdict, patchStatus string) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	stmts := []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_2', 'prj_1', 'svc_1', 'production', 'fp2', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_2', 'inc_2', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k2', 'h2')`,
		`INSERT INTO projects (id, name) VALUES ('prj_other', 'other')`,
	}
	if verdict != "" {
		stmts = append(stmts,
			`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', 'v1', 'sha256:c', '[]')`,
			`INSERT INTO verdicts (id, investigation_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
			 VALUES ('vrd_1', 'inv_1', 1, '`+verdict+`', 'pol_1', '{}', 'sha256:m', 'sha256:t', '{}')`)
	}
	if patchStatus != "" {
		stmts = append(stmts, `INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, status, provenance)
			VALUES ('pat_1', 'inv_1', 1, 'abc', '[]', '`+patchStatus+`', 'REPLAY')`)
	}
	for _, s := range stmts {
		if _, err := pool.Exec(context.Background(), s); err != nil {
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

func TestStart_QueuesOneSideJobForAProvenAttemptAndTouchesNothingElse(t *testing.T) {
	pool := seed(t, "PROVEN", "VERIFIED")
	s := &mutation.Service{Pool: pool}
	before := count(t, pool, `SELECT version FROM investigations WHERE id = 'inv_1'`)
	r, err := s.Start(context.Background(), "prj_1", "inv_1", "usr_1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != mutation.StatusRunning || r.MaxMutants != mutation.MaxMutants || r.PatchID != "pat_1" || r.VerdictID != "vrd_1" || r.Result != nil {
		t.Fatalf("run %+v", r)
	}
	if n := count(t, pool, `SELECT count(*) FROM jobs WHERE job_type = '`+queue.JobMutation+`' AND status = 'QUEUED' AND idempotency_key = 'mutation_test:`+r.ID+`'`); n != 1 {
		t.Fatalf("%d queued jobs", n)
	}
	if after := count(t, pool, `SELECT version FROM investigations WHERE id = 'inv_1'`); after != before {
		t.Errorf("the investigation changed: version %d to %d", before, after)
	}
	if n := count(t, pool, `SELECT count(*) FROM verdicts WHERE investigation_id = 'inv_1'`); n != 1 {
		t.Errorf("%d verdicts", n)
	}
	list, err := s.List(context.Background(), "prj_1", "inv_1")
	if err != nil || len(list) != 1 || list[0].ID != r.ID || list[0].Status != mutation.StatusRunning {
		t.Fatalf("list %+v, %v", list, err)
	}
}

func TestStart_Refusals(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name           string
		verdict, patch string
		project, inv   string
		max            int
		want           error
	}{
		{"a verdict that is not PROVEN", "GUILTY", "VERIFIED", "prj_1", "inv_1", 0, mutation.ErrNotProven},
		{"UNPROVEN", "UNPROVEN", "VERIFIED", "prj_1", "inv_1", 0, mutation.ErrNotProven},
		{"no verdict at all", "", "VERIFIED", "prj_1", "inv_1", 0, mutation.ErrNotProven},
		{"a PROVEN verdict without an applied patch", "PROVEN", "REJECTED_POLICY", "prj_1", "inv_1", 0, mutation.ErrNotProven},
		{"another project", "PROVEN", "VERIFIED", "prj_other", "inv_1", 0, mutation.ErrNotFound},
		{"an unknown investigation", "PROVEN", "VERIFIED", "prj_1", "inv_nope", 0, mutation.ErrNotFound},
		{"more mutants than the cap", "PROVEN", "VERIFIED", "prj_1", "inv_1", mutation.MaxMutants + 1, mutation.ErrInvalid},
		{"a negative count", "PROVEN", "VERIFIED", "prj_1", "inv_1", -1, mutation.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := seed(t, tc.verdict, tc.patch)
			s := &mutation.Service{Pool: pool}
			if _, err := s.Start(ctx, tc.project, tc.inv, "usr_1", tc.max); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if n := count(t, pool, `SELECT count(*) FROM mutation_runs`) + count(t, pool, `SELECT count(*) FROM jobs`); n != 0 {
				t.Errorf("a refused request wrote %d rows", n)
			}
		})
	}
}

func TestStart_BoundaryCounts(t *testing.T) {
	for _, n := range []int{1, mutation.MaxMutants} {
		pool := seed(t, "PROVEN", "VERIFIED")
		r, err := (&mutation.Service{Pool: pool}).Start(context.Background(), "prj_1", "inv_1", "usr_1", n)
		if err != nil || r.MaxMutants != n {
			t.Errorf("max %d: %+v, %v", n, r, err)
		}
	}
}

func TestStart_OneRunAtATimeAndAtMostThreePerInvestigation(t *testing.T) {
	pool := seed(t, "PROVEN", "VERIFIED")
	s := &mutation.Service{Pool: pool}
	ctx := context.Background()
	first, err := s.Start(ctx, "prj_1", "inv_1", "usr_1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, "prj_1", "inv_1", "usr_1", 2); !errors.Is(err, mutation.ErrRunning) {
		t.Fatalf("a second run while one runs: %v", err)
	}
	for i := 0; i < 2; i++ {
		// the job ended without a result (spent its attempts): the run shows FAILED and no longer blocks
		if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'FAILED', last_error = 'sandbox gone' WHERE job_type = 'mutation_test' AND status <> 'FAILED'`); err != nil {
			t.Fatal(err)
		}
		list, _ := s.List(ctx, "prj_1", "inv_1")
		if last := list[len(list)-1]; last.Status != mutation.StatusFailed || last.Error != "sandbox gone" {
			t.Fatalf("a run whose job failed is %+v", last)
		}
		if _, err := s.Start(ctx, "prj_1", "inv_1", "usr_1", 2); err != nil {
			t.Fatalf("run %d: %v", i+2, err)
		}
	}
	_ = first
	if _, err := pool.Exec(ctx, `UPDATE mutation_runs SET status = 'COMPLETED', completed_at = now(), result = '{}' WHERE status = 'RUNNING'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, "prj_1", "inv_1", "usr_1", 2); !errors.Is(err, mutation.ErrLimit) {
		t.Fatalf("the fourth run: %v", err)
	}
}

func TestStart_ConcurrentRequestsStartExactlyOne(t *testing.T) {
	pool := seed(t, "PROVEN", "VERIFIED")
	s := &mutation.Service{Pool: pool}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Start(context.Background(), "prj_1", "inv_1", "usr_1", 1)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, mutation.ErrRunning):
			t.Errorf("unexpected error %v", err)
		}
	}
	if ok != 1 || count(t, pool, `SELECT count(*) FROM mutation_runs`) != 1 || count(t, pool, `SELECT count(*) FROM jobs`) != 1 {
		t.Fatalf("%d started, %d runs, %d jobs", ok, count(t, pool, `SELECT count(*) FROM mutation_runs`), count(t, pool, `SELECT count(*) FROM jobs`))
	}
}

func TestList_IsScopedToTheProject(t *testing.T) {
	pool := seed(t, "PROVEN", "VERIFIED")
	s := &mutation.Service{Pool: pool}
	if _, err := s.List(context.Background(), "prj_other", "inv_1"); !errors.Is(err, mutation.ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
	if list, err := s.List(context.Background(), "prj_1", "inv_2"); err != nil || len(list) != 0 {
		t.Fatalf("an investigation with no runs: %v, %v", list, err)
	}
}
