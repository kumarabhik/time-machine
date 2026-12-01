package stages_test

// J09 (design §35.5): the Detective call reserves its provider-request allowance like every
// other agent call; with nothing left, no request is sent and the investigation stops UNRESOLVED.

import (
	"context"
	"testing"
)

func TestAnalyzeReservesAndSendsTheDetectivesAllowance(t *testing.T) {
	var req map[string]any
	pool, d := analyzingCase(t, fakeDetective(t, "", "", &req), false)
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if got := req["meta"].(map[string]any)["max_provider_requests"]; got != float64(6) {
		t.Errorf("sent max_provider_requests = %v, want 6", got)
	}
	var n int
	var state string
	if err := pool.QueryRow(context.Background(), `SELECT count(*), min(state) FROM budget_reservations
		WHERE investigation_id = 'inv_1' AND resource = 'provider_requests'`).Scan(&n, &state); err != nil {
		t.Fatal(err)
	}
	if n != 1 || state != "used" {
		t.Errorf("reservations = %d in state %q, want 1 used", n, state)
	}
}

func TestAnalyzeWithNoAgentBudgetLeftSendsNothingAndIsUnresolved(t *testing.T) {
	var req map[string]any
	pool, d := analyzingCase(t, fakeDetective(t, "", "", &req), false)
	if _, err := pool.Exec(context.Background(), `INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, allowance, state)
		VALUES ('bud_pre', 'inv_1', 'investigation', 'inv_1', 'provider_requests', 12, 12, 'used')`); err != nil {
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if req != nil {
		t.Error("a request was sent with nothing left in the budget")
	}
	if st, _ := status(t, pool); st != "UNRESOLVED" {
		t.Fatalf("state = %s, want UNRESOLVED (budget)", st)
	}
	var resource string
	if err := pool.QueryRow(context.Background(), `SELECT payload->>'resource' FROM investigation_events
		WHERE investigation_id = 'inv_1' AND event_type = 'error' ORDER BY sequence DESC LIMIT 1`).Scan(&resource); err != nil {
		t.Fatal(err)
	}
	if resource != "provider_requests" {
		t.Errorf("error event resource = %q", resource)
	}
}

// ERR-057: a Detective call that spends its whole allowance (PROVIDER_REQUEST_CAP_REACHED) stops
// the investigation UNRESOLVED (budget), like an empty budget; it is not retried.
func TestAnalyzeWhoseAllowanceTheServiceSpentIsUnresolved(t *testing.T) {
	var req map[string]any
	pool, d := analyzingCase(t, fakeDetective(t, "", "PROVIDER_REQUEST_CAP_REACHED", &req), false)
	if err := runOne(t, pool, d); err != nil {
		t.Fatalf("the stage returned %v: a spent allowance is a budget stop, not a retry", err)
	}
	if req == nil {
		t.Fatal("the request was never sent")
	}
	if st, _ := status(t, pool); st != "UNRESOLVED" {
		t.Fatalf("state = %s, want UNRESOLVED (budget)", st)
	}
	var resource string
	if err := pool.QueryRow(context.Background(), `SELECT payload->>'resource' FROM investigation_events
		WHERE investigation_id = 'inv_1' AND event_type = 'error' ORDER BY sequence DESC LIMIT 1`).Scan(&resource); err != nil {
		t.Fatal(err)
	}
	if resource != "provider_requests" {
		t.Errorf("error event resource = %q", resource)
	}
}

// X04 S24 (design §33.19, §33.2): a model that stops answering later still leaves a partial
// forensic report whose dimensions say what was learned. The causal-confidence dimension follows
// the stored hypotheses as soon as they exist, not only when a verdict is written.
func TestAnalyzeRecordsTheCausalConfidenceOfItsHypotheses(t *testing.T) {
	pool, d := analyzingCase(t, fakeDetective(t, "", "", nil), false)
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(context.Background(), `SELECT causal_confidence FROM investigations WHERE id = 'inv_1'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "SUSPECTED" {
		t.Errorf("causal_confidence = %s after the Detective's SUSPECTED hypotheses, want SUSPECTED", got)
	}
}
