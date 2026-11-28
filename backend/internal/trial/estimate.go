package trial

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/judge"
)

// attemptEstimate says how long an attempt is expected to take, from this investigation's own
// measurements (design §35.2 rule 5, DEC-056), and what the estimate is based on. ok is false when
// nothing has been measured yet or the investigation has no start time; the time cap still applies.
//   - After a verify stage has run: its measured duration (the verdict event's verify_ms), which
//     includes the image build, the slot starts and the quiet periods.
//   - Before any: the longest run measured so far × the runs the attempt needs ÷ the sandboxes.
//
// Both add the agent deadline.
func (d *Deps) attemptEstimate(ctx context.Context, e *env) (est time.Duration, basis string, ok bool, err error) {
	if e.inv.StartedAt == nil {
		return 0, "", false, nil
	}
	deadline := d.cfg.Agent.Deadline
	var verifyMS int64
	err = d.cfg.Pool.QueryRow(ctx, `SELECT (payload->>'verify_ms')::bigint FROM investigation_events
		WHERE investigation_id = $1 AND event_type = 'verdict' AND payload ? 'verify_ms' ORDER BY sequence DESC LIMIT 1`, e.id).Scan(&verifyMS)
	switch {
	case err == nil:
		verify := time.Duration(verifyMS) * time.Millisecond
		return verify + deadline, fmt.Sprintf("the previous verify stage took %s, plus the %s agent deadline", verify, deadline), true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, "", false, fmt.Errorf("trial: previous verify duration: %w", err)
	}

	var maxMS *int64
	if err := d.cfg.Pool.QueryRow(ctx, `SELECT max((sr.outcome->>'duration_ms')::bigint) FROM sandbox_runs sr
		JOIN replay_manifests rm ON rm.id = sr.manifest_id WHERE rm.investigation_id = $1 AND sr.outcome ? 'duration_ms'`, e.id).Scan(&maxMS); err != nil {
		return 0, "", false, fmt.Errorf("trial: longest measured run: %w", err)
	}
	if maxMS == nil {
		return 0, "", false, nil
	}
	in := d.loadInputs(e)
	adversarial := MaxCases
	if frozen, found, err := LoadFrozen(ctx, d.cfg.Pool, e.id); err != nil {
		return 0, "", false, err
	} else if found {
		if v, err := frozen.Validated(in.contract); err == nil {
			adversarial = len(v.Accepted())
		}
	}
	runs := (1 + in.protected.Len() + adversarial + in.holdout.Len()) * judge.RepeatsPerCase
	perSandbox := (runs + d.cfg.Caps.Sandboxes - 1) / d.cfg.Caps.Sandboxes
	longest := time.Duration(*maxMS) * time.Millisecond
	est = time.Duration(perSandbox)*longest + deadline
	return est, fmt.Sprintf("%d runs on %d sandboxes at the longest measured run of %s, plus the %s agent deadline",
		runs, d.cfg.Caps.Sandboxes, longest, deadline), true, nil
}

// attemptDoesNotFit reports, with the reason, an attempt whose estimate exceeds what is left of
// the investigation's time cap (§35.2 rule 5): it is never started, so a partial attempt never
// produces a verdict.
func (d *Deps) attemptDoesNotFit(ctx context.Context, e *env, attempt int) (bool, string, error) {
	est, basis, ok, err := d.attemptEstimate(ctx, e)
	if err != nil || !ok {
		return false, "", err
	}
	left := d.timeLeft(e)
	if est <= left {
		return false, "", nil
	}
	return true, fmt.Sprintf("attempt %d is estimated at %s (%s), more than the %s remaining of the investigation's time cap",
		attempt, est.Round(time.Second), basis, left.Round(time.Second)), nil
}
