package trial

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/judge"
)

// attemptEstimate says how long an attempt is expected to take, from this investigation's own
// measurements (design §35.2 rule 5, DEC-056), and what the estimate is based on. ok is false when
// nothing has been measured yet or the investigation has no start time; the time cap still applies.
//   - After a verify stage has run: its measured duration (the verdict event's verify_ms), which
//     includes the image build, the slot starts and the quiet periods.
//   - Before any: the median run measured so far × the runs the attempt needs ÷ the sandboxes.
//     The median, not the longest, so one cold run (a first image build, a loaded daemon) does not
//     decide it (ERR-063, DEC-069). An attempt that still runs long is stopped by the time cap.
//
// Both add the agent deadline. A stored value is a measurement only if it is a non-negative
// integer number of milliseconds; anything else (a string, a fraction, a negative number from a
// clock that went backwards) is skipped, never trusted. The arithmetic saturates, so a huge
// measurement can never overflow into a small estimate that lets an attempt start.
func (d *Deps) attemptEstimate(ctx context.Context, e *env) (est time.Duration, basis string, ok bool, err error) {
	if e.inv.StartedAt == nil {
		return 0, "", false, nil
	}
	deadline := d.cfg.Agent.Deadline
	const validMS = `(CASE WHEN jsonb_typeof(%[1]s) = 'number' THEN (%[1]s)::numeric END) >= 0
		AND (CASE WHEN jsonb_typeof(%[1]s) = 'number' THEN (%[1]s)::numeric END) = trunc(CASE WHEN jsonb_typeof(%[1]s) = 'number' THEN (%[1]s)::numeric END)`
	var verifyMS *float64
	err = d.cfg.Pool.QueryRow(ctx, `SELECT (payload->>'verify_ms')::float8 FROM investigation_events
		WHERE investigation_id = $1 AND event_type = 'verdict' AND `+fmt.Sprintf(validMS, "payload->'verify_ms'")+`
		ORDER BY sequence DESC LIMIT 1`, e.id).Scan(&verifyMS)
	switch {
	case err == nil && verifyMS != nil:
		verify := saturatingMS(*verifyMS)
		return saturatingAdd(verify, deadline), fmt.Sprintf("the previous verify stage took %s, plus the %s agent deadline", verify, deadline), true, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return 0, "", false, fmt.Errorf("trial: previous verify duration: %w", err)
	}

	var medianMS *float64
	if err := d.cfg.Pool.QueryRow(ctx, `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY (sr.outcome->>'duration_ms')::float8) FROM sandbox_runs sr
		JOIN replay_manifests rm ON rm.id = sr.manifest_id WHERE rm.investigation_id = $1 AND sr.run_type <> 'BRANCH' AND `+fmt.Sprintf(validMS, "sr.outcome->'duration_ms'"), e.id).Scan(&medianMS); err != nil {
		return 0, "", false, fmt.Errorf("trial: median measured run: %w", err)
	}
	if medianMS == nil {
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
	median := saturatingMS(*medianMS)
	est = saturatingAdd(saturatingMS(float64(perSandbox)**medianMS), deadline)
	return est, fmt.Sprintf("%d runs on %d sandboxes at the median measured run of %s, plus the %s agent deadline",
		runs, d.cfg.Caps.Sandboxes, median, deadline), true, nil
}

// saturatingMS turns milliseconds into a Duration, capped at the largest Duration.
func saturatingMS(ms float64) time.Duration {
	ns := ms * float64(time.Millisecond)
	if ns >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(ns)
}

// saturatingAdd adds two non-negative Durations, capped at the largest Duration.
func saturatingAdd(a, b time.Duration) time.Duration {
	if a > time.Duration(math.MaxInt64)-b {
		return time.Duration(math.MaxInt64)
	}
	return a + b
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
