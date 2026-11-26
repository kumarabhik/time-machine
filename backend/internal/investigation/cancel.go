package investigation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/queue"
)

// JobFinishCancel moves CANCELLING to CANCELLED after the investigation's sandboxes are gone.
const JobFinishCancel = "finish_cancel"

// cancelAttempts bounds retries when a concurrent writer moves the state first.
const cancelAttempts = 5

// Cancel requests cancellation (design doc §33.9, roadmap Q03). It is idempotent: an
// investigation that is already terminal or CANCELLING is returned unchanged, without error.
// Cancel and completion race through the versioned state update; whichever commits first wins.
//
// States that hold no sandbox (QUEUED, WAITING_FOR_CONTEXT) become CANCELLED at once and their
// queued jobs are cancelled. Working states become CANCELLING; the worker that owns the stage
// sees it, cleans up by run ID and generation, and records CANCELLED.
func Cancel(ctx context.Context, pool *pgxpool.Pool, projectID, id string) (View, error) {
	for range cancelAttempts {
		v, err := Get(ctx, pool, projectID, id)
		if err != nil {
			return v, err
		}
		from := State(v.Status)
		if IsTerminal(from) || from == Cancelling {
			return v, nil
		}
		to := Cancelling
		if from == Queued || from == WaitingForContext {
			to = Cancelled
		}
		err = cancelOnce(ctx, pool, id, from, to, v.Version)
		if errors.Is(err, ErrConflict) {
			continue // someone else moved first: re-read and decide again
		}
		if err != nil {
			return v, err
		}
		return Get(ctx, pool, projectID, id)
	}
	return View{}, fmt.Errorf("%w: cancel kept losing races", ErrConflict)
}

func cancelOnce(ctx context.Context, pool *pgxpool.Pool, id string, from, to State, version int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := Move(ctx, tx, id, from, to, version, "cancelled by user"); err != nil {
		return err
	}
	if to == Cancelling {
		if _, err := queue.Enqueue(ctx, tx, queue.NewJob{
			InvestigationID: id, Type: JobFinishCancel, IdempotencyKey: JobFinishCancel + ":" + id, MaxAttempts: 5,
		}); err != nil {
			return err
		}
	}
	if to == Cancelled {
		if _, err := tx.Exec(ctx, `UPDATE jobs SET status = 'CANCELLED', updated_at = clock_timestamp()
			WHERE investigation_id = $1 AND status = 'QUEUED'`, id); err != nil {
			return fmt.Errorf("cancel queued jobs: %w", err)
		}
	}
	return tx.Commit(ctx)
}
