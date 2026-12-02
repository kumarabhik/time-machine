package queue_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/testdb"
)

func setup(t *testing.T) (*queue.Queue, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_and_repair', 'replay', 'evt_1', 'v1', 'k', 'h')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	return &queue.Queue{Pool: pool}, pool
}

func enqueue(t *testing.T, pool *pgxpool.Pool, key string, maxAttempts int) string {
	t.Helper()
	id, err := queue.Enqueue(context.Background(), pool, queue.NewJob{
		InvestigationID: "inv_1", Type: "reproduce", Payload: map[string]string{"k": key}, IdempotencyKey: key, MaxAttempts: maxAttempts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func expireLease(t *testing.T, pool *pgxpool.Pool, jobID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE jobs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, jobID); err != nil {
		t.Fatal(err)
	}
}

func TestEnqueue_IdempotencyKeyReturnsSameJob(t *testing.T) {
	_, pool := setup(t)
	a := enqueue(t, pool, "same", 3)
	b := enqueue(t, pool, "same", 3)
	if a != b {
		t.Fatalf("idempotent enqueue gave %s and %s", a, b)
	}
}

func TestClaim_EachJobGoesToExactlyOneWorker(t *testing.T) {
	q, pool := setup(t)
	// This test is about exclusive claims, not the per-organization limit (P2-23, fair_test.go):
	// 8 workers hold 20 jobs at once, so the organization may run all of them.
	if _, err := pool.Exec(context.Background(), `UPDATE organizations SET max_running_jobs = 1000 WHERE id = 'org_default'`); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		enqueue(t, pool, "job-"+string(rune('a'+i)), 3)
	}
	var mu sync.Mutex
	seen := map[string]string{}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker := "w" + string(rune('0'+w))
			for {
				l, err := q.Claim(context.Background(), worker, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if l == nil {
					return
				}
				mu.Lock()
				if prev, dup := seen[l.JobID]; dup {
					t.Errorf("job %s claimed by %s and %s", l.JobID, prev, worker)
				}
				seen[l.JobID] = worker
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 20 {
		t.Fatalf("claimed %d jobs, want 20", len(seen))
	}
}

// S12: a lease expires, another worker reclaims; the stale worker's writes are all rejected.
func TestFencing_StaleWorkerCannotWrite(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 3)
	stale, err := q.Claim(ctx, "worker-A", time.Minute)
	if err != nil || stale == nil || stale.Token != 1 {
		t.Fatalf("first claim: %+v %v", stale, err)
	}
	expireLease(t, pool, id)
	fresh, err := q.Claim(ctx, "worker-B", time.Minute)
	if err != nil || fresh == nil || fresh.Token != 2 || fresh.Attempts != 2 {
		t.Fatalf("reclaim: %+v %v", fresh, err)
	}

	if err := q.Renew(ctx, stale, time.Minute); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("stale renew: %v, want ErrLeaseLost", err)
	}
	wrote := false
	err = q.Complete(ctx, stale, func(tx pgx.Tx) error { wrote = true; return nil })
	if !errors.Is(err, queue.ErrLeaseLost) || wrote {
		t.Errorf("stale complete: err=%v wroteResults=%v; want ErrLeaseLost and no result writes", err, wrote)
	}
	if err := q.Fail(ctx, stale, errors.New("x"), "transient", 0); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("stale fail: %v, want ErrLeaseLost", err)
	}
	if err := q.Complete(ctx, fresh, nil); err != nil {
		t.Fatalf("current owner complete: %v", err)
	}
}

// Even with no other worker, an expired lease forbids completion (lease_until > clock_timestamp()).
func TestComplete_RejectedAfterOwnLeaseExpired(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 3)
	l, _ := q.Claim(ctx, "w", time.Minute)
	expireLease(t, pool, id)
	if err := q.Complete(ctx, l, nil); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("complete after expiry: %v, want ErrLeaseLost", err)
	}
}

// Results and the state transition commit together, or not at all.
func TestComplete_ResultWriteFailureRollsBackStatus(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 3)
	l, _ := q.Claim(ctx, "w", time.Minute)
	boom := errors.New("result write failed")
	if err := q.Complete(ctx, l, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE investigations SET status = 'REPRODUCING' WHERE id = 'inv_1'`); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	var status, inv string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, id).Scan(&status)
	_ = pool.QueryRow(ctx, `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&inv)
	if status != "RUNNING" || inv != "QUEUED" {
		t.Fatalf("job=%s investigation=%s; want RUNNING/QUEUED (nothing committed)", status, inv)
	}
	if err := q.Complete(ctx, l, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE investigations SET status = 'REPRODUCING' WHERE id = 'inv_1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&inv)
	if inv != "REPRODUCING" {
		t.Fatalf("investigation = %s after successful complete", inv)
	}
}

func TestFail_RetriesThenGivesUp(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 2)
	l, _ := q.Claim(ctx, "w", time.Minute)
	if err := q.Fail(ctx, l, errors.New("docker hiccup"), "transient", 0); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, id).Scan(&status)
	if status != "QUEUED" {
		t.Fatalf("after transient failure with attempts left: %s, want QUEUED", status)
	}
	l2, _ := q.Claim(ctx, "w", time.Minute)
	if l2 == nil || l2.Attempts != 2 {
		t.Fatalf("second claim: %+v", l2)
	}
	if err := q.Fail(ctx, l2, errors.New("again"), "transient", 0); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, id).Scan(&status)
	if status != "FAILED" {
		t.Fatalf("after exhausting attempts: %s, want FAILED", status)
	}
	if l3, _ := q.Claim(ctx, "w", time.Minute); l3 != nil {
		t.Fatal("a FAILED job was claimed again")
	}
}

func TestFail_PermanentFailsImmediately_BackoffDelaysRetry(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	perm := enqueue(t, pool, "perm", 3)
	l, _ := q.Claim(ctx, "w", time.Minute)
	_ = q.Fail(ctx, l, errors.New("bad manifest"), "permanent", 0)
	var status string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, perm).Scan(&status)
	if status != "FAILED" {
		t.Fatalf("permanent failure: %s", status)
	}
	enqueue(t, pool, "later", 3)
	l, _ = q.Claim(ctx, "w", time.Minute)
	_ = q.Fail(ctx, l, errors.New("busy"), "transient", time.Hour)
	if again, _ := q.Claim(ctx, "w", time.Minute); again != nil {
		t.Fatal("job claimed before its backoff elapsed")
	}
}

func TestSweepExhausted_FailsStuckJobs(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 1)
	if l, _ := q.Claim(ctx, "w", time.Minute); l == nil {
		t.Fatal("no claim")
	}
	expireLease(t, pool, id)
	if l, _ := q.Claim(ctx, "w2", time.Minute); l != nil {
		t.Fatal("job with no attempts left was reclaimed")
	}
	swept, err := q.SweepExhausted(ctx)
	if err != nil || len(swept) != 1 || swept[0] != id {
		t.Fatalf("sweep = %v, %v", swept, err)
	}
	// F-5: the investigation is failed in the same transaction, with a reason.
	var status, reason string
	var completed bool
	_ = pool.QueryRow(ctx, `SELECT status, failure_reason, completed_at IS NOT NULL FROM investigations WHERE id = 'inv_1'`).Scan(&status, &reason, &completed)
	if status != "FAILED" || !completed || reason == "" {
		t.Fatalf("investigation = %s (reason %q, completed %v), want FAILED with reason", status, reason, completed)
	}
	// A second sweep is a no-op.
	if again, err := q.SweepExhausted(ctx); err != nil || len(again) != 0 {
		t.Fatalf("second sweep = %v, %v", again, err)
	}
}

// A terminal investigation is never overwritten by the sweep.
func TestSweepExhausted_LeavesTerminalInvestigationsAlone(t *testing.T) {
	q, pool := setup(t)
	ctx := context.Background()
	id := enqueue(t, pool, "k1", 1)
	if l, _ := q.Claim(ctx, "w", time.Minute); l == nil {
		t.Fatal("no claim")
	}
	if _, err := pool.Exec(ctx, `UPDATE investigations SET status = 'CANCELLED' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	expireLease(t, pool, id)
	if _, err := q.SweepExhausted(ctx); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = pool.QueryRow(ctx, `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&status)
	if status != "CANCELLED" {
		t.Fatalf("status = %s, want CANCELLED untouched", status)
	}
}

// A side job (a branching timeline's replay) does not own the investigation: when its attempts are
// spent after a lost worker, the job fails and the investigation carries on.
func TestSweepExhausted_ASideJobLeavesTheInvestigationAlone(t *testing.T) {
	for _, jobType := range []string{queue.JobBranch, queue.JobBisect, queue.JobReproTrial} {
		t.Run(jobType, func(t *testing.T) { sweepSideJob(t, jobType) })
	}
}

func sweepSideJob(t *testing.T, jobType string) {
	q, pool := setup(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE investigations SET status = 'ANALYZING' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	id, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: jobType, IdempotencyKey: "side", MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := q.Claim(ctx, "w", time.Minute); l == nil {
		t.Fatal("no claim")
	}
	expireLease(t, pool, id)
	swept, err := q.SweepExhausted(ctx)
	if err != nil || len(swept) != 1 || swept[0] != id {
		t.Fatalf("sweep = %v, %v", swept, err)
	}
	var inv, job string
	_ = pool.QueryRow(ctx, `SELECT i.status, j.status FROM investigations i, jobs j WHERE i.id = 'inv_1' AND j.id = $1`, id).Scan(&inv, &job)
	if inv != "ANALYZING" || job != "FAILED" {
		t.Fatalf("investigation %s, job %s: want ANALYZING and FAILED", inv, job)
	}
}
