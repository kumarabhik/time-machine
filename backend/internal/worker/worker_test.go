package worker_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/testdb"
	"timemachine/backend/internal/worker"
)

func seed(t *testing.T, status string, maxAttempts int) (*pgxpool.Pool, string) {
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
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO investigations (id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ('inv_1', 'inc_1', 'usr_1', $1, 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`, status); err != nil {
		t.Fatal(err)
	}
	job, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "stage", IdempotencyKey: "j1", MaxAttempts: maxAttempts})
	if err != nil {
		t.Fatal(err)
	}
	return pool, job
}

func newWorker(pool *pgxpool.Pool, h worker.Handler) *worker.Worker {
	return &worker.Worker{
		Queue: &queue.Queue{Pool: pool}, ID: "w1", Lease: 3 * time.Second, Poll: 20 * time.Millisecond, Backoff: time.Millisecond,
		Handlers: map[string]worker.Handler{"stage": h},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func state(t *testing.T, pool *pgxpool.Pool, job string) (inv, jobStatus, reason string) {
	t.Helper()
	var r *string
	if err := pool.QueryRow(context.Background(), `SELECT i.status, j.status, i.failure_reason FROM investigations i, jobs j WHERE i.id = 'inv_1' AND j.id = $1`, job).
		Scan(&inv, &jobStatus, &r); err != nil {
		t.Fatal(err)
	}
	if r != nil {
		reason = *r
	}
	return
}

// advance is a stage that moves QUEUED -> COLLECTING_EVIDENCE in the completion transaction.
func advance(context.Context, *queue.Lease) (worker.Result, error) {
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		_, err := investigation.Transition(ctx, tx, "inv_1", investigation.Queued, investigation.CollectingEvidence, 1, "")
		return err
	}}, nil
}

func TestWorkerCompletesWithResultsInOneTransaction(t *testing.T) {
	pool, job := seed(t, "QUEUED", 3)
	did, err := newWorker(pool, advance).RunOnce(context.Background())
	if !did || err != nil {
		t.Fatalf("RunOnce = %v, %v", did, err)
	}
	if inv, js, _ := state(t, pool, job); inv != "COLLECTING_EVIDENCE" || js != "COMPLETED" {
		t.Fatalf("inv=%s job=%s", inv, js)
	}
	if did, _ := newWorker(pool, advance).RunOnce(context.Background()); did {
		t.Fatal("a completed job was claimed again")
	}
}

func TestWorkerRetriesThenFailsInvestigationTogether(t *testing.T) {
	pool, job := seed(t, "QUEUED", 2)
	w := newWorker(pool, func(context.Context, *queue.Lease) (worker.Result, error) {
		return worker.Result{}, errors.New("docker hiccup")
	})
	ctx := context.Background()
	if _, err := w.RunOnce(ctx); err == nil {
		t.Fatal("error swallowed")
	}
	if inv, js, _ := state(t, pool, job); inv != "QUEUED" || js != "QUEUED" {
		t.Fatalf("after first failure inv=%s job=%s, want a retry", inv, js)
	}
	time.Sleep(5 * time.Millisecond) // backoff
	if _, err := w.RunOnce(ctx); err == nil {
		t.Fatal("error swallowed")
	}
	inv, js, reason := state(t, pool, job)
	if inv != "FAILED" || js != "FAILED" || reason != "stage failed: docker hiccup" {
		t.Fatalf("final: inv=%s job=%s reason=%q", inv, js, reason)
	}
}

func TestWorkerPermanentAndUnknownFailAtOnce(t *testing.T) {
	for name, h := range map[string]worker.Handler{
		"permanent": func(context.Context, *queue.Lease) (worker.Result, error) {
			return worker.Result{}, worker.Permanent(errors.New("no business contract"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool, job := seed(t, "QUEUED", 3)
			_, _ = newWorker(pool, h).RunOnce(context.Background())
			if inv, js, _ := state(t, pool, job); inv != "FAILED" || js != "FAILED" {
				t.Fatalf("inv=%s job=%s", inv, js)
			}
		})
	}
	t.Run("unknown job type", func(t *testing.T) {
		pool, job := seed(t, "QUEUED", 3)
		w := newWorker(pool, advance)
		w.Handlers = map[string]worker.Handler{}
		_, _ = w.RunOnce(context.Background())
		if inv, js, reason := state(t, pool, job); inv != "FAILED" || js != "FAILED" || reason == "" {
			t.Fatalf("inv=%s job=%s reason=%q", inv, js, reason)
		}
	})
}

// A cancel that lands while the stage runs wins: the stage's writes are void and the
// investigation is not failed on top of the cancel.
func TestWorkerDiscardsWorkWhenCancelWins(t *testing.T) {
	pool, job := seed(t, "QUEUED", 3)
	w := newWorker(pool, func(ctx context.Context, l *queue.Lease) (worker.Result, error) {
		if _, err := investigation.Cancel(ctx, pool, "prj_1", "inv_1"); err != nil {
			return worker.Result{}, err
		}
		return advance(ctx, l)
	})
	_, err := w.RunOnce(context.Background())
	if !errors.Is(err, investigation.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if inv, js, _ := state(t, pool, job); inv != "CANCELLED" || js != "FAILED" {
		t.Fatalf("inv=%s job=%s; want CANCELLED and the job settled", inv, js)
	}
}

// A worker whose lease is taken over stops and writes nothing (§33.9).
func TestWorkerStopsWhenLeaseIsLost(t *testing.T) {
	pool, job := seed(t, "QUEUED", 3)
	var sawCancel atomic.Bool
	w := newWorker(pool, func(ctx context.Context, l *queue.Lease) (worker.Result, error) {
		// Another worker takes over: the fencing token moves on.
		if _, err := pool.Exec(ctx, `UPDATE jobs SET fencing_token = fencing_token + 1 WHERE id = $1`, l.JobID); err != nil {
			return worker.Result{}, err
		}
		select {
		case <-ctx.Done():
			sawCancel.Store(true)
		case <-time.After(5 * time.Second):
		}
		return advance(ctx, l)
	})
	w.Lease = 300 * time.Millisecond
	_, err := w.RunOnce(context.Background())
	if !errors.Is(err, queue.ErrLeaseLost) || !sawCancel.Load() {
		t.Fatalf("err = %v, handler cancelled = %v", err, sawCancel.Load())
	}
	if inv, _, _ := state(t, pool, job); inv != "QUEUED" {
		t.Fatalf("a worker without the lease wrote results: inv=%s", inv)
	}
}

func TestWorkerRunDoesHousekeepingAndStops(t *testing.T) {
	pool, job := seed(t, "QUEUED", 3)
	var sweeps atomic.Int32
	w := newWorker(pool, advance)
	w.HousekeepingEvery = 20 * time.Millisecond
	w.Housekeeping = []func(context.Context) error{func(context.Context) error { sweeps.Add(1); return nil }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	// Wait for the outcome itself, not a fixed time (ERR-028: 300 ms was too short under load).
	deadline := time.Now().Add(10 * time.Second)
	for {
		inv, js, _ := state(t, pool, job)
		if inv == "COLLECTING_EVIDENCE" && js == "COMPLETED" && sweeps.Load() >= 2 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("after 10s: inv=%s job=%s sweeps=%d", inv, js, sweeps.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

// A branch's replay is a side job: spending its attempts fails the job, never the investigation.
func TestWorkerFinalFailureOfASideJobLeavesTheInvestigation(t *testing.T) {
	for _, jobType := range []string{queue.JobBranch, queue.JobBisect, queue.JobReproTrial} {
		t.Run(jobType, func(t *testing.T) { finalSideFailure(t, jobType) })
	}
}

func finalSideFailure(t *testing.T, jobType string) {
	pool, stageJob := seed(t, "ANALYZING", 1)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'COMPLETED' WHERE id = $1`, stageJob); err != nil {
		t.Fatal(err)
	}
	job, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: jobType, IdempotencyKey: "side", MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	w := newWorker(pool, nil)
	w.Handlers = map[string]worker.Handler{jobType: func(context.Context, *queue.Lease) (worker.Result, error) {
		return worker.Result{}, errors.New("docker: daemon unavailable")
	}}
	if did, err := w.RunOnce(ctx); !did || err == nil {
		t.Fatalf("did %v err %v: want the handler's error reported", did, err)
	}
	inv, jobStatus, reason := state(t, pool, job)
	if inv != "ANALYZING" || jobStatus != "FAILED" || reason != "" {
		t.Fatalf("investigation %s (reason %q), job %s: want ANALYZING untouched and the job FAILED", inv, reason, jobStatus)
	}
}
