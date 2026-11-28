// Package budget reserves an investigation's budgeted resources before they are spent (J09,
// design §33.15, §33.9, §35.5, DEC-041). A reservation is written and committed before the call
// or run it covers, under the job's lease, so it survives a crash; it is then charged, kept as
// uncertain, or released.
//
// The agent budget counts provider requests, not calls: before each agent call the worker
// reserves an allowance of min(6, remaining), sends it as meta.max_provider_requests, and charges
// max(1, provider_requests) afterwards. A lost response keeps the whole allowance (fail closed).
package budget

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// Resource is a budgeted resource (budget_reservations.resource).
type Resource string

const (
	ProviderRequests Resource = "provider_requests" // cap 12 per investigation (§35.5)
	PatchAttempts    Resource = "patch_attempts"    // cap investigations.max_patch_attempts (3)
)

// MaxPerCall is the most provider requests one agent call may send: 1 request plus 1 repair,
// each with up to 3 transport attempts (§35.5).
const MaxPerCall = 6

// ErrBudget means a resource is exhausted: the investigation stops UNRESOLVED (budget), never
// with a verdict for the interrupted attempt (FC-06, R7.5).
var ErrBudget = errors.New("budget: exhausted")

// ExhaustedError names the exhausted resource. It matches ErrBudget.
type ExhaustedError struct {
	Resource Resource
	Cap      int
	Used     int
}

func (e *ExhaustedError) Error() string {
	return fmt.Sprintf("budget: %s exhausted (%d of %d used)", e.Resource, e.Used, e.Cap)
}

// Is makes errors.Is(err, ErrBudget) true.
func (e *ExhaustedError) Is(target error) bool { return target == ErrBudget }

// Reservation is one row of budget_reservations. Amount is the allowance reserved for the call;
// a retry of the same call gets the same allowance back, even after a charge lowered the row.
type Reservation struct {
	ID       string
	Resource Resource
	Amount   int
	Reused   bool // a retry of the same call found its earlier reservation
}

// Budget reserves against the control-plane database.
type Budget struct {
	Pool *pgxpool.Pool
}

// leaseHeld is the queue's lease predicate on the job row: owner, fencing token, RUNNING status
// and an unexpired lease (§33.9). Every budget write checks it.
const leaseHeld = `EXISTS (SELECT 1 FROM jobs WHERE id = $1 AND fencing_token = $2 AND worker_id = $3
	AND status = 'RUNNING' AND lease_until > clock_timestamp())`

// Reserve reserves up to ask units of res for the investigation, never past limit, in one
// transaction under an advisory lock on the investigation and resource. key names the call or
// run: a retry with the same key gets the same reservation back instead of a second one (R7.4).
// With nothing left it returns an *ExhaustedError; with a lost lease, queue.ErrLeaseLost.
func (b *Budget) Reserve(ctx context.Context, l *queue.Lease, investigationID string, res Resource, ask, limit int, key string) (Reservation, error) {
	switch {
	case l == nil:
		return Reservation{}, errors.New("budget: a reservation needs a lease")
	case ask < 1:
		return Reservation{}, fmt.Errorf("budget: ask for at least 1 %s, not %d", res, ask)
	case limit < 1:
		return Reservation{}, fmt.Errorf("budget: the %s cap must be at least 1, not %d", res, limit)
	case key == "" || investigationID == "":
		return Reservation{}, errors.New("budget: a reservation needs an investigation and a key")
	}
	r := Reservation{ID: storage.StableID("bud", investigationID, string(res), key), Resource: res}
	err := pgx.BeginFunc(ctx, b.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1 || ':' || $2))`, investigationID, string(res)); err != nil {
			return fmt.Errorf("budget: lock: %w", err)
		}
		var held bool
		if err := tx.QueryRow(ctx, `SELECT `+leaseHeld, l.JobID, l.Token, l.WorkerID).Scan(&held); err != nil {
			return fmt.Errorf("budget: lease check: %w", err)
		}
		if !held {
			return queue.ErrLeaseLost
		}
		var state string
		var amount int
		err := tx.QueryRow(ctx, `SELECT state, COALESCE(allowance, amount)::int FROM budget_reservations WHERE id = $1`, r.ID).Scan(&state, &amount)
		switch {
		case err == nil && state != "released":
			r.Amount, r.Reused = amount, true
			return nil
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("budget: read reservation: %w", err)
		}
		var spent int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(amount), 0)::int FROM budget_reservations
			WHERE scope = 'investigation' AND scope_key = $1 AND resource = $2 AND state <> 'released'`, investigationID, string(res)).Scan(&spent); err != nil {
			return fmt.Errorf("budget: sum: %w", err)
		}
		if spent >= limit {
			return &ExhaustedError{Resource: res, Cap: limit, Used: spent}
		}
		r.Amount = min(ask, limit-spent)
		if _, err := tx.Exec(ctx, `INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, allowance, state)
			VALUES ($1, $2, 'investigation', $2, $3, $4, $4, 'reserved')
			ON CONFLICT (id) DO UPDATE SET amount = EXCLUDED.amount, allowance = EXCLUDED.allowance, state = 'reserved', updated_at = now()`,
			r.ID, investigationID, string(res), r.Amount); err != nil {
			return fmt.Errorf("budget: reserve: %w", err)
		}
		return nil
	})
	if err != nil {
		return Reservation{}, err
	}
	return r, nil
}

// Charge marks the reservation used and keeps max(1, sent) of it, so what was not sent goes back
// to the budget. A count above the allowance is kept as reported: the real spend is never hidden.
func (b *Budget) Charge(ctx context.Context, l *queue.Lease, r Reservation, sent int) error {
	if sent < 0 {
		return fmt.Errorf("budget: a negative count (%d) cannot be charged", sent)
	}
	return b.update(ctx, l, r, "used", max(1, sent))
}

// Uncertain marks a call that may have been sent but has no recorded result (§33.9). The whole
// allowance stays counted.
func (b *Budget) Uncertain(ctx context.Context, l *queue.Lease, r Reservation) error {
	return b.update(ctx, l, r, "uncertain", r.Amount)
}

// Release returns a reservation whose call was never sent.
func (b *Budget) Release(ctx context.Context, l *queue.Lease, r Reservation) error {
	return b.update(ctx, l, r, "released", r.Amount)
}

func (b *Budget) update(ctx context.Context, l *queue.Lease, r Reservation, state string, amount int) error {
	if l == nil {
		return errors.New("budget: an update needs a lease")
	}
	tag, err := b.Pool.Exec(ctx, `UPDATE budget_reservations SET state = $5, amount = $6, updated_at = now()
		WHERE id = $4 AND `+leaseHeld, l.JobID, l.Token, l.WorkerID, r.ID, state, amount)
	if err != nil {
		return fmt.Errorf("budget: %s: %w", state, err)
	}
	if tag.RowsAffected() == 0 {
		return queue.ErrLeaseLost
	}
	return nil
}

// Used is the sum of the investigation's non-released reservations of res.
func (b *Budget) Used(ctx context.Context, investigationID string, res Resource) (int, error) {
	var n int
	err := b.Pool.QueryRow(ctx, `SELECT COALESCE(sum(amount), 0)::int FROM budget_reservations
		WHERE scope = 'investigation' AND scope_key = $1 AND resource = $2 AND state <> 'released'`, investigationID, string(res)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("budget: used: %w", err)
	}
	return n, nil
}
