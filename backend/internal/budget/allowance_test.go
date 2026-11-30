package budget_test

// ERR-057 (design §35.5 rules 2 and 3): when the agent service spends a call's whole allowance it
// answers PROVIDER_REQUEST_CAP_REACHED. That is the budget running out, so AgentCall returns an
// error matching budget.ErrBudget (the callers stop the investigation UNRESOLVED) that still
// carries the service's error. Other service errors are not budget stops.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/budget"
)

func TestAgentCall_AnAllowanceSpentByTheServiceIsABudgetStop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantBudget bool
	}{
		{"cap reached", &agentclient.ServiceError{Code: "PROVIDER_REQUEST_CAP_REACHED", Message: "allowance exhausted"}, true},
		{"rate limited", &agentclient.ServiceError{Code: "PROVIDER_RATE_LIMITED"}, false},
		{"schema invalid after retry", &agentclient.ServiceError{Code: "SCHEMA_INVALID_AFTER_RETRY"}, false},
		{"transport error", errors.New("connection reset"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := seed(t)
			b := &budget.Budget{Pool: pool}
			l := lease(t, pool, "j1")
			f := &fakeCaller{err: tc.err}
			_, err := b.AgentCall(context.Background(), l, "inv_1", "prosecutor:0", 12, f, agentclient.Call{Role: "prosecutor"})
			if got := errors.Is(err, budget.ErrBudget); got != tc.wantBudget {
				t.Errorf("errors.Is(err, ErrBudget) = %v, want %v (err %v)", got, tc.wantBudget, err)
			}
			if !errors.Is(err, tc.err) {
				t.Errorf("the service's error is lost: %v", err)
			}
			if tc.wantBudget && !strings.Contains(err.Error(), "6") {
				t.Errorf("the message must name the allowance of 6: %q", err.Error())
			}
		})
	}
}
