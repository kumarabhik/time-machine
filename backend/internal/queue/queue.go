// Package queue is the PostgreSQL-backed job queue (design doc §14.3, §33.9, roadmap Q01).
//
// Execution is at-least-once. Safety comes from leases and fencing tokens:
//   - Claim takes a QUEUED job, or a RUNNING job whose lease expired, and bumps its fencing token.
//   - Every later write (Renew, Complete, Fail) re-checks owner + token + RUNNING + unexpired lease.
//     Zero affected rows means the lease was lost: the caller must stop and discard its work.
//   - Complete runs the caller's result writes in the SAME transaction, after the ownership check.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
)

// JobBranch is the replay of one branching timeline (P2-01). It is a side job: it never owns the
// investigation, so spending its attempts fails the job and leaves the investigation as it is.
const JobBranch = "branch"

// JobBisect is one step of a Git bisect (P2-03). It is a side job like JobBranch.
const JobBisect = "bisect"

// JobReproTrial is one run of a flaky-failure reproduction trial (P2-08). It is a side job too.
const JobReproTrial = "repro_trial"

// JobMutation runs the mutants of one mutation-testing run (P2-09). It is a side job too.
const JobMutation = "mutation_test"

// IsSideJob reports whether a job type never owns the investigation: spending its attempts fails the
// job only.
func IsSideJob(jobType string) bool {
	return jobType == JobBranch || jobType == JobBisect || jobType == JobReproTrial || jobType == JobMutation
}

// ErrLeaseLost means another worker owns the job now, or the lease expired.
var ErrLeaseLost = errors.New("queue: lease lost; discard this work")

// Execer is satisfied by *pgxpool.Pool and pgx.Tx, so jobs can be enqueued atomically with the
// investigation that needs them (§8.4).
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// NewJob describes work to enqueue.
type NewJob struct {
	InvestigationID string
	Type            string
	StageID         string
	Payload         any
	IdempotencyKey  string
	MaxAttempts     int
	Deadline        *time.Time
}

// Lease is a claimed job. Token is the fencing token for every later write.
type Lease struct {
	JobID           string
	InvestigationID string
	Type            string
	StageID         string
	Payload         json.RawMessage
	Attempts        int
	MaxAttempts     int
	Token           int64
	WorkerID        string
	LeaseUntil      time.Time
}

// Enqueue inserts a job. A repeated idempotency key is a no-op that returns the existing job id.
func Enqueue(ctx context.Context, db interface {
	Execer
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, j NewJob) (string, error) {
	if j.MaxAttempts <= 0 {
		j.MaxAttempts = 3
	}
	payload, err := json.Marshal(j.Payload)
	if err != nil {
		return "", fmt.Errorf("job payload: %w", err)
	}
	var id string
	err = db.QueryRow(ctx, `INSERT INTO jobs (id, investigation_id, job_type, stage_id, max_attempts, idempotency_key, payload, deadline)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8)
		ON CONFLICT (idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
		RETURNING id`,
		storage.NewID("job"), j.InvestigationID, j.Type, j.StageID, j.MaxAttempts, j.IdempotencyKey, payload, j.Deadline).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("enqueue: %w", err)
	}
	return id, nil
}

// Queue claims and settles jobs.
type Queue struct {
	Pool *pgxpool.Pool
}

// claimLock serializes claims, so the per-organization limit holds when many workers claim at the
// same moment (P2-23). A claim is one short statement, so the lock costs little.
const claimLock int64 = 0x746d5f636c61696d // "tm_claim"

// Claim takes the next runnable job for workerID, or returns (nil, nil) if there is none. It is fair
// across organizations (design §14.3, P2-23): the job comes from the organization with the fewest
// running jobs, then the oldest; an organization already running its max_running_jobs gets none.
// A job whose lease expired is not running: it is counted as free and can be reclaimed.
func (q *Queue) Claim(ctx context.Context, workerID string, lease time.Duration) (*Lease, error) {
	var l Lease
	err := pgx.BeginFunc(ctx, q.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, claimLock); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
		WITH running AS (
		    SELECT p.organization_id AS org, count(*) AS n
		    FROM jobs j
		    JOIN investigations i ON i.id = j.investigation_id
		    JOIN incidents inc ON inc.id = i.incident_id
		    JOIN projects p ON p.id = inc.project_id
		    WHERE j.status = 'RUNNING' AND j.lease_until >= clock_timestamp()
		    GROUP BY p.organization_id
		), candidate AS (
		    SELECT j.id FROM jobs j
		    JOIN investigations i ON i.id = j.investigation_id
		    JOIN incidents inc ON inc.id = i.incident_id
		    JOIN projects p ON p.id = inc.project_id
		    JOIN organizations o ON o.id = p.organization_id
		    LEFT JOIN running r ON r.org = p.organization_id
		    WHERE (j.status = 'QUEUED' OR (j.status = 'RUNNING' AND j.lease_until < clock_timestamp()))
		      AND j.next_run_at <= clock_timestamp()
		      AND j.attempts < j.max_attempts
		      AND COALESCE(r.n, 0) < o.max_running_jobs
		    ORDER BY COALESCE(r.n, 0), j.next_run_at, j.id
		    FOR UPDATE OF j SKIP LOCKED
		    LIMIT 1
		)
		UPDATE jobs SET status = 'RUNNING', worker_id = $1,
		       lease_until = clock_timestamp() + $2::interval,
		       attempts = attempts + 1, fencing_token = fencing_token + 1, updated_at = clock_timestamp()
		WHERE id IN (SELECT id FROM candidate)
		RETURNING id, investigation_id, job_type, COALESCE(stage_id, ''), payload, attempts, max_attempts,
		          fencing_token, worker_id, lease_until`,
			workerID, interval(lease)).
			Scan(&l.JobID, &l.InvestigationID, &l.Type, &l.StageID, &l.Payload, &l.Attempts, &l.MaxAttempts,
				&l.Token, &l.WorkerID, &l.LeaseUntil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	return &l, nil
}

func interval(d time.Duration) string { return fmt.Sprintf("%d milliseconds", d.Milliseconds()) }

// ownership is the predicate every post-claim write uses (§33.9).
const ownership = `id = $1 AND fencing_token = $2 AND worker_id = $3 AND status = 'RUNNING' AND lease_until > clock_timestamp()`

// Renew extends the lease. ErrLeaseLost means stop working immediately.
func (q *Queue) Renew(ctx context.Context, l *Lease, lease time.Duration) error {
	var until time.Time
	err := q.Pool.QueryRow(ctx, `UPDATE jobs SET lease_until = clock_timestamp() + $4::interval, updated_at = clock_timestamp()
		WHERE `+ownership+` RETURNING lease_until`, l.JobID, l.Token, l.WorkerID, interval(lease)).Scan(&until)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("renew: %w", err)
	}
	l.LeaseUntil = until
	return nil
}

// Complete marks the job COMPLETED and runs writeResults in the same transaction, only if this
// worker still owns the job. If writeResults fails, nothing is committed and the job stays owned.
func (q *Queue) Complete(ctx context.Context, l *Lease, writeResults func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, q.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE jobs SET status = 'COMPLETED', lease_until = NULL, updated_at = clock_timestamp()
			WHERE `+ownership, l.JobID, l.Token, l.WorkerID)
		if err != nil {
			return fmt.Errorf("complete: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return ErrLeaseLost
		}
		if writeResults != nil {
			return writeResults(tx)
		}
		return nil
	})
}

// Fail settles a failed attempt. A retryable failure with attempts left goes back to QUEUED
// after backoff; otherwise the job is FAILED.
func (q *Queue) Fail(ctx context.Context, l *Lease, cause error, retryClass string, backoff time.Duration) error {
	_, err := q.FailWith(ctx, l, cause, retryClass, backoff, nil)
	return err
}

// FailWith is Fail plus onFinal: when this attempt leaves the job FAILED (permanent, or no
// attempts left), onFinal runs in the SAME transaction, so the job and its investigation fail
// together (review F-5 for the non-crash path). final reports whether the job is now FAILED.
func (q *Queue) FailWith(ctx context.Context, l *Lease, cause error, retryClass string, backoff time.Duration, onFinal func(pgx.Tx) error) (final bool, err error) {
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	err = pgx.BeginFunc(ctx, q.Pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `UPDATE jobs SET
			    status = CASE WHEN $4 = 'transient' AND attempts < max_attempts THEN 'QUEUED' ELSE 'FAILED' END,
			    next_run_at = clock_timestamp() + $5::interval,
			    retry_class = $4, last_error = $6, lease_until = NULL, worker_id = NULL, updated_at = clock_timestamp()
			WHERE `+ownership+` RETURNING status`, l.JobID, l.Token, l.WorkerID, retryClass, interval(backoff), msg).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return fmt.Errorf("fail: %w", err)
		}
		final = status == "FAILED"
		if final && onFinal != nil {
			return onFinal(tx)
		}
		return nil
	})
	return final, err
}

// SweepExhausted fails jobs whose lease expired with no attempts left, and in the SAME transaction
// moves their investigations to FAILED (unless already terminal), so a worker crash on the last
// attempt can never leave a job or an investigation stuck in RUNNING (review F-5). The worker calls
// it every lease period. Returns the affected job ids.
func (q *Queue) SweepExhausted(ctx context.Context) ([]string, error) {
	var ids []string
	err := pgx.BeginFunc(ctx, q.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `UPDATE jobs SET status = 'FAILED', retry_class = COALESCE(retry_class, 'infra'),
			    last_error = COALESCE(last_error, 'attempt budget exhausted after lease expiry'), lease_until = NULL,
			    updated_at = clock_timestamp()
			WHERE status = 'RUNNING' AND lease_until < clock_timestamp() AND attempts >= max_attempts
			RETURNING id, investigation_id, job_type`)
		if err != nil {
			return fmt.Errorf("sweep jobs: %w", err)
		}
		var invs []string
		for rows.Next() {
			var id, inv, jobType string
			if err := rows.Scan(&id, &inv, &jobType); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			if !IsSideJob(jobType) {
				invs = append(invs, inv)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(invs) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE investigations SET status = 'FAILED', version = version + 1,
			    completed_at = now(),
			    failure_reason = COALESCE(failure_reason, 'infra: worker lost on the final attempt (attempt budget exhausted)')
			WHERE id = ANY($1) AND status NOT IN ('COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED')`, invs)
		if err != nil {
			return fmt.Errorf("sweep investigations: %w", err)
		}
		return nil
	})
	return ids, err
}
