package judge

// StatelessConflict and AdequacyState (spec task 4, K5). Expected results come from the create
// contract's rule order and from design §33.5 and assumption A-2.

import (
	"encoding/json"
	"testing"
)

func req(body string) CaseRequest {
	return CaseRequest{Method: "POST", Path: "/api/payments", Body: json.RawMessage(body)}
}

func TestStatelessConflict(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	good := payBody("cus_a", 5000, "USD", 3)
	bad := "{bad"
	tests := []struct {
		name     string
		rule     string
		req      CaseRequest
		conflict bool
	}{
		{"a valid request for the valid rule", "valid_payment", req(good), false},
		{"installments 0 cannot be a valid payment: invalid_installments applies first", "valid_payment", req(payBody("cus_a", 5000, "USD", 0)), true},
		{"installments 0 for the rule that is named after it", "invalid_installments", req(payBody("cus_a", 5000, "USD", 0)), false},
		{"a valid body does not trigger invalid_amount", "invalid_amount", req(good), true},
		{"amount 0 triggers invalid_amount", "invalid_amount", req(payBody("cus_a", 0, "USD", 2)), false},
		{"installments as a string triggers invalid_installments", "invalid_installments", req(payBody("cus_a", 1000, "USD", "0")), false},
		{"a field rule that is listed later is preempted by an earlier one", "invalid_installments", req(payBody("cus_a", 0, "USD", 0)), true},
		{"more installments than minor units", "installments_exceed_amount", req(payBody("cus_a", 3, "USD", 5)), false},
		{"installments within the amount do not trigger it", "installments_exceed_amount", req(payBody("cus_a", 10, "USD", 5)), true},
		{"malformed JSON triggers malformed_json", "malformed_json", CaseRequest{Method: "POST", Path: "/api/payments", RawBody: &bad}, false},
		{"valid JSON does not", "malformed_json", req(good), true},
		{"a state rule cannot be checked without the fixture: accepted", "customer_closed", req(good), false},
		{"a state rule is still preempted by a field error", "customer_closed", req(payBody("cus_a", 5000, "USD", 0)), true},
		{"insufficient funds with a valid body", "insufficient_funds", req(payBody("cus_b", 60000, "USD", 2)), false},
		{"idempotency replay with a valid body", "idempotency_replay", req(good), false},
		{"the valid rule is preempted by a malformed body", "valid_payment", CaseRequest{Method: "POST", Path: "/api/payments", RawBody: &bad}, true},
		{"an unknown rule", "no_such_rule", req(good), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := StatelessConflict(c, tc.rule, tc.req)
			if (got != "") != tc.conflict {
				t.Errorf("StatelessConflict = %q, want a conflict: %v", got, tc.conflict)
			}
		})
	}
	t.Run("no contract is always a conflict", func(t *testing.T) {
		if StatelessConflict(nil, "valid_payment", req(good)) == "" {
			t.Error("a nil contract must never be consistent")
		}
	})
}

func TestAdequacyState(t *testing.T) {
	tests := []struct {
		name string
		a    Adequacy
		want CheckState
	}{
		{"3 valid, 3 invalid, all varied", Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 6}, Pass},
		{"4 and 4, the 8-case budget", Adequacy{Accepted: 8, Valid: 4, Invalid: 4, Varied: 4}, Pass},
		{"2 on the valid branch", Adequacy{Accepted: 6, Valid: 2, Invalid: 4, Varied: 6}, Missing},
		{"2 on the invalid branch", Adequacy{Accepted: 6, Valid: 4, Invalid: 2, Varied: 6}, Missing},
		{"5 in total", Adequacy{Accepted: 5, Valid: 3, Invalid: 2, Varied: 5}, Missing},
		{"6 in total, enough on each branch", Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 3}, Pass},
		{"9 in total", Adequacy{Accepted: 9, Valid: 4, Invalid: 5, Varied: 9}, Missing},
		{"just under half varied", Adequacy{Accepted: 7, Valid: 3, Invalid: 4, Varied: 3}, Missing},
		{"exactly half varied", Adequacy{Accepted: 8, Valid: 4, Invalid: 4, Varied: 4}, Pass},
		{"none accepted", Adequacy{Rejected: 8}, Missing},
		{"the counts do not add up: valid + invalid is not accepted", Adequacy{Accepted: 6, Valid: 3, Invalid: 2, Varied: 6}, Missing},
	}
	for _, tc := range tests {
		if got := AdequacyState(tc.a); got != tc.want {
			t.Errorf("%s: AdequacyState(%+v) = %q, want %q", tc.name, tc.a, got, tc.want)
		}
	}
}
