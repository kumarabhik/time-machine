package stages

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/worker"
)

// FinishCancel completes a cancellation (§14.2 "Cancelling → Cancelled: cleanup recorded",
// §33.9, roadmap W4). It runs as its own job, so it works even when the worker that owned the
// cancelled stage has died:
//  1. every other RUNNING job of the investigation becomes CANCELLED. Its worker fails the
//     ownership predicate on its next renewal or settle, stops, and its results never land;
//  2. each of those jobs' sandboxes is removed by exact run ID (job) and generation (token);
//  3. CANCELLING → CANCELLED, with the cleaned runs recorded in the status event.
//
// A cleanup failure is returned, so the job retries; the investigation stays CANCELLING until
// cleanup is recorded, and the reaper remains the backstop.
func (d *Deps) FinishCancel(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	st, err := d.load(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if st.Status != investigation.Cancelling {
		return worker.Result{}, worker.Permanent(fmt.Errorf("finish_cancel found investigation in %s", st.Status))
	}

	type run struct {
		job   string
		token int64
	}
	var runs []run
	rows, err := d.Pool.Query(ctx, `UPDATE jobs SET status = 'CANCELLED', lease_until = NULL, updated_at = clock_timestamp(),
		    last_error = COALESCE(last_error, 'investigation cancelled')
		WHERE investigation_id = $1 AND id <> $2 AND status IN ('RUNNING', 'QUEUED')
		RETURNING id, fencing_token, (worker_id IS NOT NULL)`, l.InvestigationID, l.JobID)
	if err != nil {
		return worker.Result{}, fmt.Errorf("cancel jobs: %w", err)
	}
	for rows.Next() {
		var r run
		var claimed bool
		if err := rows.Scan(&r.job, &r.token, &claimed); err != nil {
			rows.Close()
			return worker.Result{}, err
		}
		if claimed && r.token > 0 {
			runs = append(runs, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return worker.Result{}, err
	}

	var cleaned []string
	var errs []error
	for _, r := range runs {
		if err := d.cleanupRun(ctx, r.job, int(r.token)); err != nil {
			errs = append(errs, fmt.Errorf("cleanup %s/g%d: %w", r.job, r.token, err))
			continue
		}
		cleaned = append(cleaned, fmt.Sprintf("%s/g%d", r.job, r.token))
	}
	if err := errors.Join(errs...); err != nil {
		return worker.Result{}, err
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		reason := "cleanup recorded"
		if len(cleaned) > 0 {
			reason = fmt.Sprintf("cleanup recorded: %v", cleaned)
		}
		_, err := investigation.Move(ctx, tx, l.InvestigationID, investigation.Cancelling, investigation.Cancelled, st.Version, reason)
		return err
	}}, nil
}

// cleanupRun removes one run's containers and network (Docker) by exact run ID and generation.
func (d *Deps) cleanupRun(ctx context.Context, runID string, generation int) error {
	if d.CleanupRun != nil {
		return d.CleanupRun(ctx, runID, generation)
	}
	if d.Engine == nil {
		return errors.New("no sandbox engine configured")
	}
	return d.Engine.Docker.CleanupRun(ctx, runID, generation, d.Engine.DBContainer)
}
