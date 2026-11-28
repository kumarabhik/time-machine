package trial

// J09 (design §35.5, §33.15, R7): every agent call reserves provider requests before it is sent,
// every attempt reserves a patch attempt, and an exhausted budget is a budget stop with no verdict.

import (
	"context"
	"testing"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/budget"
)

func (fx *fixture) spent(res budget.Resource) string {
	fx.t.Helper()
	return fx.scalar(`SELECT COALESCE(sum(amount), 0)::int FROM budget_reservations WHERE investigation_id = 'inv_1' AND resource = $1 AND state <> 'released'`, string(res))
}

// prespend stores reservations already used up by earlier calls of the investigation.
func (fx *fixture) prespend(res budget.Resource, amount int) {
	fx.t.Helper()
	if _, err := fx.pool.Exec(context.Background(), `INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, allowance, state)
		VALUES ('bud_pre_'||$1, 'inv_1', 'investigation', 'inv_1', $1, $2, $2, 'used')`, string(res), amount); err != nil {
		fx.t.Fatal(err)
	}
}

func TestBudget_EveryAgentCallCarriesItsReservedAllowanceAndIsCharged(t *testing.T) {
	fx := newFixture(t)
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	for _, role := range []string{"defense", "prosecutor"} {
		c := fx.agents.callsOf(role)
		if len(c) != 1 || c[0].Allowance != budget.MaxPerCall {
			t.Errorf("%s calls = %+v, want one with allowance %d", role, c, budget.MaxPerCall)
		}
	}
	// each fake LIVE answer reports 1 provider request: the rest of each allowance is refunded
	if got := fx.spent(budget.ProviderRequests); got != "2" {
		t.Errorf("provider requests spent = %s, want 1 + 1", got)
	}
	if got := fx.spent(budget.PatchAttempts); got != "1" {
		t.Errorf("patch attempts spent = %s, want 1", got)
	}
}

func TestBudget_AnAnswerWithoutACountIsChargedItsWholeAllowance(t *testing.T) {
	fx := newFixture(t)
	fx.agents.NoCount = true
	fx.mustStage(StageDefense)
	fx.mustStage(StageProsecute)
	if got := fx.spent(budget.ProviderRequests); got != "12" {
		t.Errorf("provider requests spent = %s, want 6 + 6 (DEC-052)", got)
	}
}

func TestBudget_AnExhaustedAgentBudgetIsABudgetStopAndSendsNothing(t *testing.T) {
	fx := newFixture(t)
	fx.prespend(budget.ProviderRequests, 12)
	fx.mustStage(StageDefense)
	if fx.status() != "UNRESOLVED" {
		t.Fatalf("status = %s, want UNRESOLVED (budget)", fx.status())
	}
	errs := fx.events("error")
	if len(errs) != 1 || errs[0]["kind"] != "budget" || errs[0]["resource"] != "provider_requests" {
		t.Fatalf("error events = %v", errs)
	}
	if n := len(fx.agents.callsOf("defense")); n != 0 {
		t.Errorf("%d Defense calls with nothing left", n)
	}
	if got := fx.scalar(`SELECT count(*) FROM verdicts`); got != "0" {
		t.Errorf("%s verdicts: a budget stop issues none (FC-06)", got)
	}
}

func TestBudget_TheLastAllowanceIsWhatRemains(t *testing.T) {
	fx := newFixture(t)
	fx.prespend(budget.ProviderRequests, 10)
	fx.mustStage(StageDefense)
	if c := fx.agents.callsOf("defense"); len(c) != 1 || c[0].Allowance != 2 {
		t.Fatalf("defense calls = %+v, want one with the 2 that remain of 12", c)
	}
}

func TestBudget_ALostResponseKeepsTheWholeAllowanceAndIsRetried(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Err = map[string]error{"defense": context.DeadlineExceeded}
	if h, _ := fx.stage(StageDefense); h == nil || isPermanent(h) {
		t.Fatalf("handler error = %v, want a retryable error", h)
	}
	if got := fx.scalar(`SELECT state FROM budget_reservations WHERE investigation_id = 'inv_1' AND resource = 'provider_requests'`); got != "uncertain" {
		t.Errorf("state = %s, want uncertain", got)
	}
	if got := fx.spent(budget.ProviderRequests); got != "6" {
		t.Errorf("spent = %s, want the whole allowance of 6 (§35.5 rule 4)", got)
	}
	// the retry reuses the reservation and its allowance: no second reservation
	fx.agents.Err = nil
	fx.mustStage(StageDefense)
	if got := fx.scalar(`SELECT count(*) FROM budget_reservations WHERE investigation_id = 'inv_1' AND resource = 'provider_requests'`); got != "1" {
		t.Errorf("%s reservations, want the one reused (R7.4)", got)
	}
	if c := fx.agents.callsOf("defense"); len(c) != 2 || c[1].Allowance != c[0].Allowance {
		t.Errorf("calls = %+v: the retry sends the same allowance", c)
	}
}

func TestBudget_ACallRefusedBeforeSendingIsReleased(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Err = map[string]error{"defense": agentclient.ErrNotSent}
	_, _ = fx.stage(StageDefense)
	if got := fx.spent(budget.ProviderRequests); got != "0" {
		t.Errorf("spent = %s, want 0: nothing was sent", got)
	}
}
