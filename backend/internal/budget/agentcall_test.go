package budget_test

// Design §35.5 rules 2 to 4: reserve min(6, remaining) before the call, send it as the allowance,
// charge max(1, provider_requests) after it, keep the whole allowance when the outcome is unknown,
// and send nothing when nothing remains.

import (
	"context"
	"errors"
	"testing"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/storage"
)

type fakeCaller struct {
	calls []agentclient.Call
	resp  agentclient.Response
	err   error
}

func (f *fakeCaller) Do(_ context.Context, c agentclient.Call) (agentclient.Response, error) {
	f.calls = append(f.calls, c)
	return f.resp, f.err
}

func intp(n int) *int { return &n }

func budgetID(key string) string {
	return storage.StableID("bud", "inv_1", string(budget.ProviderRequests), key)
}

func state(t *testing.T, b *budget.Budget, key string) string {
	t.Helper()
	var s string
	if err := b.Pool.QueryRow(context.Background(), `SELECT state FROM budget_reservations WHERE id = $1`,
		budgetID(key)).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAgentCall_SettlesTheReservationByWhatHappened(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resp      agentclient.Response
		err       error
		wantUsed  int
		wantState string
	}{
		{"a replay hit is charged 1", agentclient.Response{ProviderRequests: intp(0)}, nil, 1, "used"},
		{"a live answer is charged what it sent", agentclient.Response{ProviderRequests: intp(3)}, nil, 3, "used"},
		{"an answer with no count is charged the whole allowance (DEC-052)", agentclient.Response{}, nil, 6, "used"},
		{"a service error is charged the whole allowance", agentclient.Response{}, &agentclient.ServiceError{Code: "PROVIDER_REQUEST_CAP_REACHED"}, 6, "used"},
		{"an invalid answer is charged the whole allowance", agentclient.Response{}, agentclient.ErrInvalidResponse, 6, "used"},
		{"a lost response stays uncertain and counted (§33.9)", agentclient.Response{}, errors.New("read: connection reset"), 6, "uncertain"},
		{"a call never sent is released", agentclient.Response{}, agentclient.ErrNotSent, 0, "released"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := seed(t)
			b := &budget.Budget{Pool: pool}
			l := lease(t, pool, "j1")
			f := &fakeCaller{resp: tc.resp, err: tc.err}
			_, err := b.AgentCall(context.Background(), l, "inv_1", "defense:1", 12, f, agentclient.Call{Role: "defense"})
			if !errors.Is(err, tc.err) {
				t.Errorf("err = %v, want %v", err, tc.err)
			}
			if len(f.calls) != 1 || f.calls[0].MaxProviderRequests != 6 {
				t.Fatalf("calls = %+v, want one with allowance 6", f.calls)
			}
			if n := used(t, b, budget.ProviderRequests); n != tc.wantUsed {
				t.Errorf("used = %d, want %d", n, tc.wantUsed)
			}
			if s := state(t, b, "defense:1"); s != tc.wantState {
				t.Errorf("state = %s, want %s", s, tc.wantState)
			}
		})
	}
}

func TestAgentCall_SendsWhatRemainsAndNothingWhenNoneRemains(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	ctx := context.Background()
	f := &fakeCaller{} // no count: each call is charged its whole allowance
	for _, key := range []string{"detective", "prosecutor"} {
		if _, err := b.AgentCall(ctx, l, "inv_1", key, 14, f, agentclient.Call{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.AgentCall(ctx, l, "inv_1", "defense:1", 14, f, agentclient.Call{}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[2].MaxProviderRequests; got != 2 {
		t.Errorf("third allowance = %d, want the 2 that remain of 14", got)
	}
	_, err := b.AgentCall(ctx, l, "inv_1", "defense:2", 14, f, agentclient.Call{})
	if !errors.Is(err, budget.ErrBudget) {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	if len(f.calls) != 3 {
		t.Errorf("%d calls: with nothing remaining no request is sent", len(f.calls))
	}
}
