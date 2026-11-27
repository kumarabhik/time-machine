package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"timemachine/backend/internal/mockrec"
)

// MockBaseURL is where a dependency's calls go when the case has a mock plan: the strict mock
// in the trusted runner container, one path prefix per dependency.
func MockBaseURL(dependency string) string { return "http://runner:9001/" + dependency }

// loadMockPlan loads the plan through the runner's loopback control port. The runner was just
// started, so its listener may need a moment; the plan is loaded before the app exists.
func (sb *Sandbox) loadMockPlan(ctx context.Context, plan mockrec.Plan) error {
	in, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err = sb.d.Run(ctx, bytes.NewReader(in), "exec", "-i", sb.Runner, "/usr/local/bin/runner", "mock-plan")
		if err == nil || !strings.Contains(err.Error(), "connection refused") || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err != nil {
		return fmt.Errorf("load mock plan: %w", err)
	}
	return nil
}

// NewMockCase starts the next case on a reused sandbox (S09, DEC-048): the runner drops the
// previous plan and every recorded call, then loads plan. A refused plan leaves no plan, so the
// case's calls are all unexpected.
func (sb *Sandbox) NewMockCase(ctx context.Context, plan mockrec.Plan) error {
	in, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	if _, err := sb.d.Run(ctx, bytes.NewReader(in), "exec", "-i", sb.Runner, "/usr/local/bin/runner", "mock-case"); err != nil {
		return fmt.Errorf("%w: new mock case: %v", ErrInfra, err)
	}
	return nil
}

// MockMark returns the number of recorded calls so far (for per-step recordings).
func (sb *Sandbox) MockMark(ctx context.Context) (int, error) {
	out, err := sb.d.Run(ctx, nil, "exec", sb.Runner, "/usr/local/bin/runner", "mock-mark")
	if err != nil {
		return 0, fmt.Errorf("mock mark: %w", err)
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// MockRecording reads the trusted call recording, limited to calls after since.
func (sb *Sandbox) MockRecording(ctx context.Context, since int) (mockrec.Recording, error) {
	out, err := sb.d.Run(ctx, nil, "exec", sb.Runner, "/usr/local/bin/runner", "mock-recording", "-since", strconv.Itoa(since))
	if err != nil {
		return mockrec.Recording{}, fmt.Errorf("mock recording: %w", err)
	}
	var rec mockrec.Recording
	if err := json.Unmarshal(out, &rec); err != nil {
		return mockrec.Recording{}, fmt.Errorf("mock recording output: %w", err)
	}
	return rec, nil
}
