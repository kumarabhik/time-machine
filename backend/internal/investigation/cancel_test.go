package investigation_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
)

func jobStatus(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `SELECT status FROM jobs WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCancelIsIdempotentPerState(t *testing.T) {
	cases := []struct {
		from, want string
	}{
		{"QUEUED", "CANCELLED"},
		{"WAITING_FOR_CONTEXT", "CANCELLED"},
		{"VALIDATING", "CANCELLING"},
		{"REPRODUCING", "CANCELLING"},
		{"CANCELLING", "CANCELLING"},
		{"COMPLETED", "COMPLETED"},
		{"FAILED", "FAILED"},
	}
	for _, c := range cases {
		t.Run(c.from, func(t *testing.T) {
			pool := seedInvestigation(t, c.from)
			ctx := context.Background()
			job, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "investigate", IdempotencyKey: "j1"})
			if err != nil {
				t.Fatal(err)
			}
			for i := range 2 { // the second call must change nothing
				v, err := investigation.Cancel(ctx, pool, "prj_1", "inv_1")
				if err != nil {
					t.Fatalf("cancel %d: %v", i+1, err)
				}
				if v.Status != c.want {
					t.Fatalf("cancel %d: state %s, want %s", i+1, v.Status, c.want)
				}
			}
			wantJob := "QUEUED"
			if c.want == "CANCELLED" {
				wantJob = "CANCELLED"
			}
			if got := jobStatus(t, pool, job); got != wantJob {
				t.Errorf("queued job = %s, want %s", got, wantJob)
			}
		})
	}
}

func TestCancelNotFound(t *testing.T) {
	pool := seedInvestigation(t, "QUEUED")
	for _, c := range []struct{ project, id string }{{"prj_1", "inv_nope"}, {"prj_other", "inv_1"}} {
		if _, err := investigation.Cancel(context.Background(), pool, c.project, c.id); !errors.Is(err, investigation.ErrNotFound) {
			t.Fatalf("%v: err = %v", c, err)
		}
	}
}

// Q03 (§33.9): a worker completing the validation stage races a user's cancel. The worker's job
// completion, its results and its state transition commit together or not at all, so exactly
// one side wins, and a cancel that wins leaves no completed job and no results behind.
func TestCancelRacesWorkerCompletion(t *testing.T) {
	wins := map[string]int{}
	defer func() { t.Logf("winners over 20 runs: %v", wins) }()
	for i := range 20 {
		pool := seedInvestigation(t, "VALIDATING")
		ctx := context.Background()
		q := &queue.Queue{Pool: pool}
		if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "validate", IdempotencyKey: "v1"}); err != nil {
			t.Fatal(err)
		}
		lease, err := q.Claim(ctx, "worker_a", time.Minute)
		if err != nil || lease == nil {
			t.Fatalf("claim: %v %v", lease, err)
		}

		var wg sync.WaitGroup
		var completeErr, cancelErr error
		var cancelView investigation.View
		wg.Add(2)
		go func() {
			defer wg.Done()
			completeErr = q.Complete(ctx, lease, func(tx pgx.Tx) error {
				if _, err := investigation.Transition(ctx, tx, "inv_1", investigation.Validating, investigation.Completed, 1, ""); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO investigation_events (id, investigation_id, sequence, event_type, payload)
					VALUES ('ev_result', 'inv_1', 1, 'verdict', '{"verdict":"PROVEN"}')`)
				return err
			})
		}()
		go func() {
			defer wg.Done()
			cancelView, cancelErr = investigation.Cancel(ctx, pool, "prj_1", "inv_1")
		}()
		wg.Wait()

		if cancelErr != nil {
			t.Fatalf("run %d: cancel failed: %v", i, cancelErr)
		}
		v, err := investigation.Get(ctx, pool, "prj_1", "inv_1")
		if err != nil {
			t.Fatal(err)
		}
		var results int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM investigation_events WHERE investigation_id = 'inv_1' AND event_type = 'verdict'`).Scan(&results)
		job := jobStatus(t, pool, lease.JobID)

		wins[v.Status]++
		switch v.Status {
		case "COMPLETED": // the worker committed first; cancel saw a terminal state and changed nothing
			if completeErr != nil || job != "COMPLETED" || results != 1 || cancelView.Status != "COMPLETED" {
				t.Fatalf("run %d: completion won but complete=%v job=%s results=%d cancel saw %s", i, completeErr, job, results, cancelView.Status)
			}
		case "CANCELLING": // the cancel committed first; the worker's whole transaction rolled back
			if !errors.Is(completeErr, investigation.ErrConflict) || job != "RUNNING" || results != 0 {
				t.Fatalf("run %d: cancel won but complete=%v job=%s results=%d", i, completeErr, job, results)
			}
		default:
			t.Fatalf("run %d: final state %s", i, v.Status)
		}
	}
}

// The two orderings of the race, made deterministic, so each branch is proven on every run.
func claimValidation(t *testing.T) (*pgxpool.Pool, *queue.Queue, *queue.Lease) {
	t.Helper()
	pool := seedInvestigation(t, "VALIDATING")
	ctx := context.Background()
	q := &queue.Queue{Pool: pool}
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "validate", IdempotencyKey: "v1"}); err != nil {
		t.Fatal(err)
	}
	lease, err := q.Claim(ctx, "worker_a", time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("claim: %v %v", lease, err)
	}
	return pool, q, lease
}

func completeValidation(ctx context.Context, q *queue.Queue, lease *queue.Lease) error {
	return q.Complete(ctx, lease, func(tx pgx.Tx) error {
		_, err := investigation.Transition(ctx, tx, "inv_1", investigation.Validating, investigation.Completed, 1, "")
		return err
	})
}

func TestCompletionBeforeCancel(t *testing.T) {
	pool, q, lease := claimValidation(t)
	ctx := context.Background()
	if err := completeValidation(ctx, q, lease); err != nil {
		t.Fatal(err)
	}
	v, err := investigation.Cancel(ctx, pool, "prj_1", "inv_1")
	if err != nil || v.Status != "COMPLETED" {
		t.Fatalf("cancel after completion = %s, %v; want COMPLETED unchanged", v.Status, err)
	}
	if got := jobStatus(t, pool, lease.JobID); got != "COMPLETED" {
		t.Fatalf("job = %s", got)
	}
}

func TestCancelBeforeCompletion(t *testing.T) {
	pool, q, lease := claimValidation(t)
	ctx := context.Background()
	if v, err := investigation.Cancel(ctx, pool, "prj_1", "inv_1"); err != nil || v.Status != "CANCELLING" {
		t.Fatalf("cancel = %s, %v", v.Status, err)
	}
	if err := completeValidation(ctx, q, lease); !errors.Is(err, investigation.ErrConflict) {
		t.Fatalf("late completion err = %v, want ErrConflict", err)
	}
	if got := jobStatus(t, pool, lease.JobID); got != "RUNNING" {
		t.Fatalf("job = %s; a rejected completion must not mark the job COMPLETED", got)
	}
}
