package reprotrial_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/testdb"
)

// seed creates a project, an investigation in status with the given reproduction status, and
// (when manifest is set) one manifest version.
func seed(t *testing.T, status, reproduction string, manifest bool) *pgxpool.Pool {
	t.Helper()
	return seedWith(t, status, reproduction, manifest, "{}")
}

// seedWith is seed with the manifest content (manifests are immutable once written, invariant 6).
func seedWith(t *testing.T, status, reproduction string, manifest bool, content string) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	stmts := []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:` + strings.Repeat("0", 64) + `')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, status, reproduction_status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', '` + status + `', '` + reproduction + `', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`,
	}
	if manifest {
		stmts = append(stmts, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
			VALUES ('man_1', 'inv_1', 1, '`+content+`', 'sha256:`+strings.Repeat("a", 64)+`', 'APPROXIMATE', '{}')`)
	}
	for _, s := range stmts {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s[:50], err)
		}
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, q string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStartQueuesOneJobPerRun(t *testing.T) {
	pool := seed(t, "INCONCLUSIVE", "MISMATCHED", true)
	svc := &reprotrial.Service{Pool: pool}
	tr, err := svc.Start(context.Background(), "prj_1", "inv_1", "usr_1", 4)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tr.ID, "rt_") || tr.InvestigationID != "inv_1" || tr.Status != reprotrial.StatusRunning || tr.RunsRequested != 4 || len(tr.Runs) != 4 || tr.Summary != nil {
		t.Fatalf("trial %+v", tr)
	}
	for i, r := range tr.Runs {
		if r.No != i+1 || r.Status != reprotrial.Queued {
			t.Errorf("run %d: %+v", i, r)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM jobs WHERE job_type = $1 AND payload->>'trial_id' = $2`, queue.JobReproTrial, tr.ID); n != 4 {
		t.Fatalf("jobs = %d, want 4", n)
	}
	if n := count(t, pool, `SELECT count(DISTINCT payload->>'run_no') FROM jobs WHERE job_type = $1`, queue.JobReproTrial); n != 4 {
		t.Fatalf("distinct run numbers = %d", n)
	}
	// Starting a trial changes nothing about the investigation.
	var st, repro string
	var version int
	_ = pool.QueryRow(context.Background(), `SELECT status, reproduction_status, version FROM investigations WHERE id = 'inv_1'`).Scan(&st, &repro, &version)
	if st != "INCONCLUSIVE" || repro != "MISMATCHED" || version != 1 {
		t.Fatalf("investigation %s %s v%d", st, repro, version)
	}
}

func TestStartDefaultsToFiveRuns(t *testing.T) {
	svc := &reprotrial.Service{Pool: seed(t, "COMPLETED", "MATCHED", true)}
	tr, err := svc.Start(context.Background(), "prj_1", "inv_1", "usr_1", 0)
	if err != nil || tr.RunsRequested != reprotrial.DefaultRuns || reprotrial.DefaultRuns != 5 {
		t.Fatalf("trial %+v, err %v", tr, err)
	}
}

func TestStartRefusals(t *testing.T) {
	ctx := context.Background()
	for _, runs := range []int{1, -1, 11} {
		svc := &reprotrial.Service{Pool: seed(t, "COMPLETED", "MATCHED", true)}
		if _, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", runs); !errors.Is(err, reprotrial.ErrInvalid) {
			t.Errorf("runs %d: err = %v, want ErrInvalid", runs, err)
		}
	}
	t.Run("another project sees nothing", func(t *testing.T) {
		svc := &reprotrial.Service{Pool: seed(t, "COMPLETED", "MATCHED", true)}
		if _, err := svc.Start(ctx, "prj_2", "inv_1", "usr_1", 3); !errors.Is(err, reprotrial.ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if _, err := svc.List(ctx, "prj_2", "inv_1"); !errors.Is(err, reprotrial.ErrNotFound) {
			t.Fatalf("list err = %v", err)
		}
	})
	for _, c := range []struct {
		name, status, repro string
		manifest            bool
	}{
		{"no baseline attempted yet", "ANALYZING", "NOT_ATTEMPTED", true},
		{"no manifest", "INCONCLUSIVE", "MISMATCHED", false},
		{"cancelling", "CANCELLING", "MATCHED", true},
		{"cancelled", "CANCELLED", "MATCHED", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			pool := seed(t, c.status, c.repro, c.manifest)
			if _, err := (&reprotrial.Service{Pool: pool}).Start(ctx, "prj_1", "inv_1", "usr_1", 3); !errors.Is(err, reprotrial.ErrNotReady) {
				t.Fatalf("err = %v, want ErrNotReady", err)
			}
			if n := count(t, pool, `SELECT count(*) FROM reproduction_trials`); n != 0 {
				t.Fatalf("%d trials stored by a refused request", n)
			}
		})
	}
}

// One running trial at a time, also under concurrent requests; at most three in total.
func TestStartOneRunningAndAtMostThree(t *testing.T) {
	pool := seed(t, "COMPLETED", "MATCHED", true)
	svc := &reprotrial.Service{Pool: pool}
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = svc.Start(ctx, "prj_1", "inv_1", "usr_1", 2)
		}(i)
	}
	wg.Wait()
	ok, running := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, reprotrial.ErrRunning):
			running++
		default:
			t.Errorf("unexpected error %v", err)
		}
	}
	if ok != 1 || running != 7 || count(t, pool, `SELECT count(*) FROM reproduction_trials`) != 1 {
		t.Fatalf("%d started, %d refused as running", ok, running)
	}
	for i := 0; i < reprotrial.MaxTrials-1; i++ {
		if _, err := pool.Exec(ctx, `UPDATE reproduction_trials SET status = 'COMPLETED', completed_at = now(), result = '{}' WHERE status = 'RUNNING'`); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", 2); err != nil {
			t.Fatalf("trial %d: %v", i+2, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE reproduction_trials SET status = 'COMPLETED', completed_at = now(), result = '{}' WHERE status = 'RUNNING'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", 2); !errors.Is(err, reprotrial.ErrLimit) {
		t.Fatalf("fourth: err = %v, want ErrLimit", err)
	}
}

// A run whose job ended without writing a result (a worker lost on its last attempt) is shown as
// ERROR, and once every run is settled the trial is shown completed, so it never hangs RUNNING.
func TestListSettlesARunWhoseJobEndedWithoutAResult(t *testing.T) {
	pool := seed(t, "COMPLETED", "MATCHED", true)
	svc := &reprotrial.Service{Pool: pool}
	ctx := context.Background()
	tr, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'FAILED' WHERE payload->>'trial_id' = $1 AND payload->>'run_no' = '2'`, tr.ID); err != nil {
		t.Fatal(err)
	}
	items, err := svc.List(ctx, "prj_1", "inv_1")
	if err != nil || len(items) != 1 || items[0].Status != reprotrial.StatusRunning || items[0].Runs[1].Status != reprotrial.Errored || items[0].Runs[0].Status != reprotrial.Queued {
		t.Fatalf("items %+v err %v", items, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'FAILED' WHERE payload->>'trial_id' = $1`, tr.ID); err != nil {
		t.Fatal(err)
	}
	items, _ = svc.List(ctx, "prj_1", "inv_1")
	got := items[0]
	if got.Status != reprotrial.StatusCompleted || got.Summary == nil || got.Summary.Classification != reprotrial.Undetermined || got.Summary.Errors != 2 {
		t.Fatalf("trial %+v summary %+v", got, got.Summary)
	}
	// And a new trial can start: the stale one is closed for good when the next one is asked for.
	if _, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", 2); err != nil {
		t.Fatalf("start after a stale trial: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM reproduction_trials WHERE status = 'COMPLETED'`); n != 1 {
		t.Fatalf("completed trials = %d, want the stale one closed", n)
	}
}
