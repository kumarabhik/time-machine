package budget_test

// Edge-case audit (docs/EDGE_CASE_AUDIT.md) B1 and B3.

import (
	"context"
	"errors"
	"testing"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/queue"
)

// B1: the cap is per investigation. Another investigation's spending never counts here.
func TestReserve_AnotherInvestigationsSpendingDoesNotCount(t *testing.T) {
	pool := seed(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_2', 'prj_1', 'svc_1', 'production', 'fp2', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_2', 'inc_2', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k2', 'h2')`,
		`INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, allowance, state)
		 VALUES ('bud_other', 'inv_2', 'investigation', 'inv_2', 'provider_requests', 12, 12, 'used')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	b := &budget.Budget{Pool: pool}
	r, err := b.Reserve(ctx, lease(t, pool, "j1"), "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	if err != nil || r.Amount != 6 {
		t.Fatalf("reservation = %+v, %v: inv_2 used its own 12, inv_1 still has 12", r, err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 6 {
		t.Errorf("inv_1 used = %d, want 6", n)
	}
}

// expiringCaller answers successfully, but the worker's lease expires while it waits.
type expiringCaller struct {
	expire func()
	count  int
}

func (c *expiringCaller) Do(context.Context, agentclient.Call) (agentclient.Response, error) {
	c.expire()
	return agentclient.Response{ProviderRequests: &c.count}, nil
}

// B3: the lease is lost after the call answered and before the charge. The worker must discard
// the stage, and the whole allowance stays counted: the call may well have cost money.
func TestAgentCall_ALeaseLostAfterTheAnswerKeepsTheAllowanceCounted(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	c := &expiringCaller{count: 1, expire: func() {
		if _, err := pool.Exec(context.Background(), `UPDATE jobs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, l.JobID); err != nil {
			t.Error(err)
		}
	}}
	_, err := b.AgentCall(context.Background(), l, "inv_1", "defense:1", 12, c, agentclient.Call{Role: "defense"})
	if !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost so the stage is discarded", err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 6 {
		t.Errorf("used = %d, want the whole allowance of 6 still counted", n)
	}
	if s := state(t, b, "defense:1"); s != "reserved" {
		t.Errorf("state = %s, want reserved (never settled by a worker that lost its lease)", s)
	}
}
