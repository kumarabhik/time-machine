package stages_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/stages"
)

// runningStage puts inv_1 in VALIDATING with a stage job claimed by another worker.
func runningStage(t *testing.T) (*pgxpool.Pool, *queue.Lease) {
	t.Helper()
	pool := seedDemo(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE investigations SET status = 'VALIDATING' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "validate", IdempotencyKey: "v1"}); err != nil {
		t.Fatal(err)
	}
	l, err := (&queue.Queue{Pool: pool}).Claim(ctx, "w_old", time.Minute)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	if v, err := investigation.Cancel(ctx, pool, "prj_1", "inv_1"); err != nil || v.Status != "CANCELLING" {
		t.Fatalf("cancel = %s, %v", v.Status, err)
	}
	return pool, l
}

func TestFinishCancelStopsOldWorkerAndCleansItsRun(t *testing.T) {
	pool, old := runningStage(t)
	ctx := context.Background()
	d := deps(t, pool)
	var cleaned []string
	d.CleanupRun = func(_ context.Context, runID string, gen int) error {
		cleaned = append(cleaned, fmt.Sprintf("%s/g%d", runID, gen))
		return nil
	}
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	st, _ := status(t, pool)
	var oldStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1`, old.JobID).Scan(&oldStatus)
	want := fmt.Sprintf("%s/g%d", old.JobID, old.Token)
	if st != "CANCELLED" || oldStatus != "CANCELLED" || len(cleaned) != 1 || cleaned[0] != want {
		t.Fatalf("state %s, old job %s, cleaned %v (want %s)", st, oldStatus, cleaned, want)
	}
	// The old worker finishing late can't write anything.
	if err := (&queue.Queue{Pool: pool}).Complete(ctx, old, nil); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("late completion err = %v, want ErrLeaseLost", err)
	}
	got := events(t, pool)
	if len(got) < 2 || got[len(got)-2] != "status:CANCELLING" || got[len(got)-1] != "status:CANCELLED" {
		t.Fatalf("events %v", got)
	}
}

func TestFinishCancelRetriesWhenCleanupFails(t *testing.T) {
	pool, _ := runningStage(t)
	d := deps(t, pool)
	d.CleanupRun = func(context.Context, string, int) error { return errors.New("docker unreachable") }
	if err := runOne(t, pool, d); err == nil {
		t.Fatal("cleanup failure swallowed")
	}
	if st, _ := status(t, pool); st != "CANCELLING" {
		t.Fatalf("state %s: CANCELLED must wait until cleanup is recorded", st)
	}
	var queued int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM jobs WHERE job_type = $1 AND status = 'QUEUED'`, stages.JobFinishCancel).Scan(&queued)
	if queued != 1 {
		t.Fatalf("finisher not queued for retry (%d)", queued)
	}
}
