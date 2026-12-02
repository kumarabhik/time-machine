package worker_test

// P2-23 (design §14.3): one worker process runs Concurrency claim loops, each with its own worker
// ID (the fencing token and lease predicate still guard every write), and one housekeeping loop.

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/worker"
)

func TestWorkerRunsConcurrencyLoopsWithDistinctIDs(t *testing.T) {
	pool, _ := seed(t, "QUEUED", 3)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE organizations SET max_running_jobs = 10 WHERE id = 'org_default'`); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "slow", IdempotencyKey: fmt.Sprintf("s%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	var running, peak atomic.Int32
	var mu sync.Mutex
	ids := map[string]bool{}
	release := make(chan struct{})
	slow := func(_ context.Context, l *queue.Lease) (worker.Result, error) {
		n := running.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		mu.Lock()
		ids[l.WorkerID] = true
		mu.Unlock()
		<-release
		running.Add(-1)
		return worker.Result{Write: func(context.Context, pgx.Tx) error { return nil }}, nil
	}
	w := newWorker(pool, advance)
	w.Handlers["slow"] = slow
	w.Concurrency = 3
	var sweeps atomic.Int32
	w.HousekeepingEvery = 20 * time.Millisecond
	w.Housekeeping = []func(context.Context) error{func(context.Context) error { sweeps.Add(1); return nil }}
	rctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.Run(rctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for peak.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	if got := peak.Load(); got != 3 {
		t.Errorf("peak concurrent jobs = %d, want 3", got)
	}
	mu.Lock()
	if len(ids) != 3 {
		t.Errorf("worker IDs = %v, want 3 distinct", ids)
	}
	mu.Unlock()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if sweeps.Load() < 1 {
		t.Error("housekeeping never ran")
	}
}

func TestWorkerConcurrencyBounds(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want int
	}{{0, 1}, {-1, 1}, {1, 1}, {8, 8}, {9, 8}, {1 << 30, 8}} {
		if got := worker.EffectiveConcurrency(tc.n); got != tc.want {
			t.Errorf("EffectiveConcurrency(%d) = %d, want %d", tc.n, got, tc.want)
		}
	}
}
