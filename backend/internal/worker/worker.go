// Package worker runs investigation stages from the job queue (design doc §14, §33.9).
//
// One loop: claim a job, run its stage while renewing the lease, then settle it. A stage never
// writes to the database itself; it returns a Result whose writes run inside queue.Complete,
// after the ownership check, in one transaction with the job's completion (§33.9). If the lease
// is lost, or the investigation's state moved (a cancel won the race), the work is discarded.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/sandbox"
)

// Result is what a successful stage commits.
type Result struct {
	// Write runs inside the completion transaction, after the ownership check: state
	// transitions, results, progress events and the next job.
	Write func(ctx context.Context, tx pgx.Tx) error
}

// Handler runs one job. ctx is cancelled if the lease is lost or the worker stops.
type Handler func(ctx context.Context, l *queue.Lease) (Result, error)

// permanentError marks a failure that retrying cannot fix (bad input, missing contract).
type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent wraps err so the job fails without retries.
func Permanent(err error) error { return permanentError{err} }

// Worker processes jobs.
type Worker struct {
	Queue    *queue.Queue
	ID       string
	Lease    time.Duration // default 30s; renewed every Lease/3
	Poll     time.Duration // idle wait between claims, default 500ms
	Backoff  time.Duration // retry delay for transient failures, default 2s
	Handlers map[string]Handler
	Log      *slog.Logger
	// Housekeeping runs every HousekeepingEvery (default Lease): the exhausted-job sweep, the
	// sandbox reaper. Errors are logged, never fatal.
	Housekeeping      []func(ctx context.Context) error
	HousekeepingEvery time.Duration
	// Concurrency is how many claim loops this process runs (P2-23), 1 to MaxConcurrency; each loop
	// has its own worker ID (ID/1, ID/2, ...; just ID when there is one). Housekeeping runs once.
	Concurrency int
}

// MaxConcurrency bounds Concurrency; more loops would only queue behind the sandbox admission limits.
const MaxConcurrency = 8

// EffectiveConcurrency is n clamped to 1..MaxConcurrency.
func EffectiveConcurrency(n int) int {
	return min(max(n, 1), MaxConcurrency)
}

func (w *Worker) defaults() {
	if w.Lease == 0 {
		w.Lease = 30 * time.Second
	}
	if w.Poll == 0 {
		w.Poll = 500 * time.Millisecond
	}
	if w.Backoff == 0 {
		w.Backoff = 2 * time.Second
	}
	if w.HousekeepingEvery == 0 {
		w.HousekeepingEvery = w.Lease
	}
	if w.Log == nil {
		w.Log = slog.Default()
	}
}

// Run processes jobs until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	w.defaults()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.housekeeping(ctx)
	}()
	n := EffectiveConcurrency(w.Concurrency)
	if n == 1 {
		w.loop(ctx)
		wg.Wait()
		return nil
	}
	for i := range n {
		loop := *w
		loop.ID = fmt.Sprintf("%s/%d", w.ID, i+1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			loop.loop(ctx)
		}()
	}
	wg.Wait()
	return nil
}

// loop claims and runs jobs until ctx is done.
func (w *Worker) loop(ctx context.Context) {
	for {
		did, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			w.Log.Error("worker step", "worker", w.ID, "error", err)
		}
		if did {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.Poll):
		}
	}
}

func (w *Worker) housekeeping(ctx context.Context) {
	t := time.NewTicker(w.HousekeepingEvery)
	defer t.Stop()
	for {
		for _, h := range w.Housekeeping {
			if err := h(ctx); err != nil && ctx.Err() == nil {
				w.Log.Error("housekeeping", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Outcome of one RunOnce, for tests and logs.
const (
	outcomeCompleted = "completed"
	outcomeRetried   = "retried"
	outcomeFailed    = "failed"
	outcomeDiscarded = "discarded"
)

// RunOnce claims and processes at most one job. It reports whether a job was claimed.
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	w.defaults()
	l, err := w.Queue.Claim(ctx, w.ID, w.Lease)
	if err != nil || l == nil {
		return false, err
	}
	outcome, err := w.process(ctx, l)
	w.Log.Info("job", "job", l.JobID, "type", l.Type, "investigation", l.InvestigationID, "attempt", l.Attempts, "outcome", outcome, "error", err)
	return true, err
}

func (w *Worker) process(ctx context.Context, l *queue.Lease) (string, error) {
	h, ok := w.Handlers[l.Type]
	if !ok {
		return w.fail(ctx, l, Permanent(fmt.Errorf("no handler for job type %q", l.Type)))
	}

	hctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var lost bool
	var mu sync.Mutex
	stop := make(chan struct{})
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		t := time.NewTicker(w.Lease / 3)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-hctx.Done():
				return
			case <-t.C:
				if err := w.Queue.Renew(hctx, l, w.Lease); err != nil {
					if errors.Is(err, queue.ErrLeaseLost) {
						mu.Lock()
						lost = true
						mu.Unlock()
						cancel()
						return
					}
					w.Log.Warn("lease renewal", "job", l.JobID, "error", err)
				}
			}
		}
	}()
	res, herr := h(hctx, l)
	close(stop)
	<-renewed
	mu.Lock()
	wasLost := lost
	mu.Unlock()
	if wasLost {
		return outcomeDiscarded, queue.ErrLeaseLost // another worker owns it now
	}
	if herr != nil {
		return w.fail(ctx, l, herr)
	}

	err := w.Queue.Complete(ctx, l, func(tx pgx.Tx) error {
		if res.Write == nil {
			return nil
		}
		return res.Write(ctx, tx)
	})
	switch {
	case err == nil:
		return outcomeCompleted, nil
	case errors.Is(err, queue.ErrLeaseLost):
		return outcomeDiscarded, err
	case errors.Is(err, investigation.ErrConflict):
		// The investigation moved under us (cancel won, §33.9): the results are void. Settle the
		// job without touching the investigation.
		_, ferr := w.Queue.FailWith(ctx, l, fmt.Errorf("superseded: %w", err), "permanent", 0, nil)
		return outcomeDiscarded, errors.Join(err, ferr)
	default:
		return w.fail(ctx, l, err)
	}
}

// fail settles a failed attempt; a final failure fails the investigation in the same
// transaction, unless it already ended or is being cancelled.
func (w *Worker) fail(ctx context.Context, l *queue.Lease, cause error) (string, error) {
	class := "transient"
	var p permanentError
	if errors.As(cause, &p) {
		class = "permanent"
	}
	reason := cause.Error()
	if errors.Is(cause, sandbox.ErrInfra) {
		reason = "infra: " + reason
	}
	final, err := w.Queue.FailWith(ctx, l, cause, class, w.Backoff, func(tx pgx.Tx) error {
		if l.Type == queue.JobBranch {
			return nil // a side job never fails the investigation
		}
		_, err := tx.Exec(ctx, `UPDATE investigations SET status = 'FAILED', version = version + 1, completed_at = now(),
			    failure_reason = COALESCE(failure_reason, $2)
			WHERE id = $1 AND status NOT IN ('COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED', 'CANCELLING')`,
			l.InvestigationID, fmt.Sprintf("%s failed: %s", l.Type, reason))
		return err
	})
	if err != nil {
		return outcomeDiscarded, errors.Join(cause, err)
	}
	if final {
		return outcomeFailed, cause
	}
	return outcomeRetried, cause
}
