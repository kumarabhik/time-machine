package trial

// Spec task 4 (K5), requirement R3: Prosecutor case validation against the schema and the
// business contract, the trial's own "varied" decision, and adequacy. Expected results come from
// the contract (rules, statuses, error codes, row effects, calls, fields), DEC-033 (case ids),
// design §33.3 and §33.5 and assumption A-2.

import (
	"encoding/json"
	"strings"
	"testing"

	"timemachine/backend/internal/judge"
)

func validate(t *testing.T, cases ...obj) Validated {
	t.Helper()
	return newValidator(t).ValidateCases(contractOf(t, "payments-create.yaml"), captured, raws(cases...))
}

func validateRaw(t *testing.T, raw ...json.RawMessage) Validated {
	t.Helper()
	return newValidator(t).ValidateCases(contractOf(t, "payments-create.yaml"), captured, raw)
}

func wantAccepted(t *testing.T, v Validated, id string) CaseVerdict {
	t.Helper()
	for _, c := range v.Cases {
		if c.CaseID == id {
			if !c.Accepted || c.RejectReason != "" {
				t.Errorf("case %s: want accepted, got %+v", id, c)
			}
			return c
		}
	}
	t.Errorf("no verdict for case %s in %+v", id, v.Cases)
	return CaseVerdict{}
}

func wantRejected(t *testing.T, v Validated, id, reason string) {
	t.Helper()
	for _, c := range v.Cases {
		if c.CaseID == id {
			if c.Accepted || c.RejectReason == "" {
				t.Errorf("case %s: want rejected with a reason, got %+v", id, c)
			} else if !strings.Contains(c.RejectReason, reason) {
				t.Errorf("case %s: reason %q does not mention %q", id, c.RejectReason, reason)
			}
			return
		}
	}
	t.Errorf("no verdict for case %s in %+v", id, v.Cases)
}

func TestValidateCases_AGoodSetIsAcceptedWithItsAdequacy(t *testing.T) {
	v := validate(t, goodSet()...)
	for _, id := range []string{"P1", "P2", "P3", "P4", "P5", "P6"} {
		wantAccepted(t, v, id)
	}
	want := judge.Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 6, Rejected: 0}
	if v.Adequacy != want {
		t.Errorf("adequacy = %+v, want %+v", v.Adequacy, want)
	}
	if judge.AdequacyState(v.Adequacy) != judge.Pass {
		t.Error("a set of 3 valid and 3 invalid varied cases must be adequate")
	}
	if n := len(v.Accepted()); n != 6 {
		t.Errorf("Accepted() = %d cases, want 6", n)
	}
	for _, c := range v.Accepted() {
		if c.Suite != judge.SuiteAdversarial {
			t.Errorf("case %s has suite %q, want adversarial", c.CaseID, c.Suite)
		}
	}
}

func TestValidateCases_BranchIsDecidedByTheRulesStatuses(t *testing.T) {
	v := validate(t, goodSet()...)
	valid := map[string]bool{"P1": true, "P2": true, "P3": true}
	for _, c := range v.Cases {
		if c.Valid != valid[c.CaseID] {
			t.Errorf("case %s: Valid = %v (rule %s)", c.CaseID, c.Valid, c.ContractRule)
		}
	}
}

// ---- rejections ---------------------------------------------------------------------------

func TestValidateCases_Rejections(t *testing.T) {
	// mutate changes a clone of the base case; reason must appear in the stored reject reason.
	tests := []struct {
		name   string
		base   func() obj
		mutate func(c obj)
		reason string
	}{
		// schema, DEC-033
		{"an id of the human-suite form (PT)", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["case_id"] = "PT1" }, "schema"},
		{"an id of the holdout form (H)", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["case_id"] = "H1" }, "schema"},
		{"a lower-case id", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["case_id"] = "p1" }, "schema"},
		{"no contract_rule (DEC-033)", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { delete(c, "contract_rule") }, "contract_rule"},
		{"an unsupported assertion", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["error_message"] = "free text" }, "schema"},
		{"an unknown top-level field", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["weird"] = 1 }, "schema"},
		{"no_panic false", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["no_panic"] = false }, "schema"},
		{"a row effect that is not in the vocabulary", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"payments": "exactly_two"} }, "schema"},
		{"an empty step list", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["steps"] = []any{} }, "schema"},
		{"no allowed_status", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { delete(expectMap(c), "allowed_status") }, "schema"},
		{"an empty intent", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["intent"] = "" }, "schema"},

		// contract, R3.2
		{"a rule the contract does not have", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { c["contract_rule"] = "no_such_rule" }, "no_such_rule"},
		{"a status the rule does not allow", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["allowed_status"] = []int{200} }, "allowed_status"},
		{"statuses of which one is not allowed", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["allowed_status"] = []int{400, 422, 500} }, "allowed_status"},
		{"an error code that differs", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["error_code"] = "BAD_REQUEST" }, "error_code"},
		{"an error code on a rule that has none", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["error_code"] = "OK" }, "error_code"},
		{"outbound calls that differ from the rule (valid path)", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["outbound_calls"] = 0 }, "outbound_calls"},
		{"outbound calls on an invalid path", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["outbound_calls"] = 1 }, "outbound_calls"},

		// contract, row effects and fields (K-DEC-009)
		{"a row insert on an invalid path", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["row_effects"] = obj{"payments": "insert_one"} }, "row_effects"},
		{"payments unchanged on the valid path", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"payments": "unchanged"} }, "row_effects"},
		{"no insert into payments on the valid path", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"payments": "no_insert"} }, "row_effects"},
		{"accounts unchanged on the valid path", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"accounts": "unchanged"} }, "row_effects"},
		{"insert_one on the ledger of an invalid path", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["row_effects"] = obj{"ledger_entries": "insert_one"} }, "row_effects"},
		{"insert_one on the ledger of the valid path, which inserts two rows", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"ledger_entries": "insert_one"} }, "row_effects"},
		{"a table the contract does not inspect", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["row_effects"] = obj{"users": "unchanged"} }, "row_effects"},
		{"a required field the rule does not promise", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { expectMap(c)["required_fields"] = []string{"receipt_url"} }, "required_fields"},
		{"a required field on a rule with no response fields", func() obj { return invalidInstallments("P1", -1) }, func(c obj) { expectMap(c)["required_fields"] = []string{"payment_id"} }, "required_fields"},

		// the route, R3.11
		{"another path", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { lastRequest(c)["path"] = "/api/refunds" }, "route"},
		{"another method", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { lastRequest(c)["method"] = "GET" }, "route"},
		{"a last step on another route after a good first step", func() obj { return validCase("P1", 5000, 3) }, func(c obj) {
			c["steps"] = []any{lastStep(c), obj{"request": obj{"method": "POST", "path": "/api/payments/pay_1/refund", "body": obj{"amount": 1}}}}
		}, "route"},

		// the request must be able to trigger the named rule, R3.3
		{"the valid rule with installments 0", func() obj { return validCase("P1", 5000, 3) }, func(c obj) { lastRequest(c)["body"] = payment("cus_a", 5000, "USD", 0) }, "cannot trigger"},
		{"invalid_amount with a valid body", func() obj { return invalidAmount("P1", 0) }, func(c obj) { lastRequest(c)["body"] = payment("cus_a", 5000, "USD", 3) }, "cannot trigger"},
		{"malformed_json with valid JSON", func() obj { return malformed("P1") }, func(c obj) { lastRequest(c)["raw_body"] = `{"amount":1}` }, "cannot trigger"},
		{"installments_exceed_amount with enough minor units", func() obj {
			return pcase("P1", "installments_exceed_amount", payment("cus_a", 3, "USD", 5), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0))
		}, func(c obj) { lastRequest(c)["body"] = payment("cus_a", 10, "USD", 5) }, "cannot trigger"},
		{"a state rule preempted by a field error", func() obj {
			return pcase("P1", "customer_closed", payment("cus_a", 5000, "USD", 3), expectOf([]int{403, 422}, "CUSTOMER_CLOSED", rowsUntouched, 0))
		}, func(c obj) { lastRequest(c)["body"] = payment("cus_a", 5000, "USD", 0) }, "cannot trigger"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if v := validate(t, tc.base()); !v.Cases[0].Accepted { // positive control: the unmutated case is fine
				t.Fatalf("the base case must be accepted: %+v", v.Cases[0])
			}
			c := clone(tc.base())
			tc.mutate(c)
			v := validate(t, c)
			if len(v.Cases) != 1 {
				t.Fatalf("want one verdict, got %+v", v.Cases)
			}
			wantRejected(t, v, v.Cases[0].CaseID, tc.reason)
			if v.Adequacy.Accepted != 0 || v.Adequacy.Rejected != 1 {
				t.Errorf("adequacy = %+v: a rejected case must count only as rejected", v.Adequacy)
			}
			if len(v.Accepted()) != 0 {
				t.Error("a rejected case must not be handed to the runner")
			}
		})
	}
}

// Cases for rules that read the fixture are accepted on the contract fields alone.
func TestValidateCases_StatefulRulesAreAcceptedOnTheirContractFields(t *testing.T) {
	good := payment("cus_a", 5000, "USD", 3)
	cases := []obj{
		pcase("P1", "customer_closed", good, expectOf([]int{403, 422}, "CUSTOMER_CLOSED", rowsUntouched, 0)),
		pcase("P2", "currency_mismatch", payment("cus_a", 5000, "EUR", 3), expectOf([]int{422}, "CURRENCY_MISMATCH", rowsUntouched, 0)),
		pcase("P3", "insufficient_funds", payment("cus_b", 60000, "USD", 2), expectOf([]int{402}, "INSUFFICIENT_FUNDS", rowsUntouched, 0)),
		pcase("P4", "customer_not_found", payment("cus_zzz", 5000, "USD", 3), expectOf([]int{404}, "CUSTOMER_NOT_FOUND", rowsUntouched, 0)),
		pcase("P5", "idempotency_conflict", obj{"customer_id": "cus_a", "amount": 6000, "currency": "USD", "installments": 1, "idempotency_key": "k1"},
			expectOf([]int{409}, "IDEMPOTENCY_CONFLICT", rowsUntouched, 0)),
		pcase("P6", "idempotency_replay", obj{"customer_id": "cus_a", "amount": 5000, "currency": "USD", "installments": 1, "idempotency_key": "k1"},
			expectOf([]int{200}, "", rowsUntouched, 0, "payment_id", "status")),
	}
	v := validate(t, cases...)
	for _, c := range cases {
		wantAccepted(t, v, c["case_id"].(string))
	}
}

func TestValidateCases_ErrorCodeAndCallsMayBeOmitted(t *testing.T) {
	c := invalidInstallments("P1", -1)
	delete(expectMap(c), "error_code")
	delete(expectMap(c), "outbound_calls")
	delete(expectMap(c), "row_effects")
	wantAccepted(t, validate(t, c), "P1") // the Judge applies the contract's values anyway (R3.16)
}

func TestValidateCases_RejectsADuplicateIDAndNonJSON(t *testing.T) {
	v := validate(t, validCase("P1", 5000, 3), validCase("P1", 9000, 3))
	if !v.Cases[0].Accepted {
		t.Errorf("the first P1 must stand: %+v", v.Cases[0])
	}
	if v.Cases[1].Accepted || !strings.Contains(v.Cases[1].RejectReason, "duplicate") {
		t.Errorf("the second P1 must be rejected as a duplicate: %+v", v.Cases[1])
	}
	v = validateRaw(t, json.RawMessage(`{{{`), json.RawMessage(`"a string"`), json.RawMessage(`null`), js(validCase("P1", 5000, 3)))
	for i := 0; i < 3; i++ {
		c := v.Cases[i]
		if c.Accepted || c.RejectReason == "" || c.CaseID == "" {
			t.Errorf("input %d must be rejected with a reason and a stable id: %+v", i, c)
		}
	}
	ids := map[string]bool{}
	for _, c := range v.Cases {
		if ids[c.CaseID] {
			t.Errorf("case id %q is used twice: rejected inputs need distinct ids", c.CaseID)
		}
		ids[c.CaseID] = true
	}
	wantAccepted(t, v, "P1")
}

func TestValidateCases_TheNinthCaseIsOverTheBudget(t *testing.T) {
	var cases []obj
	for i := 1; i <= 9; i++ {
		cases = append(cases, validCase("P"+string(rune('0'+i)), 1000+i, 3))
	}
	v := validate(t, cases...)
	for i := 0; i < 8; i++ {
		if !v.Cases[i].Accepted {
			t.Errorf("case %d must be accepted: %+v", i+1, v.Cases[i])
		}
	}
	if v.Cases[8].Accepted || !strings.Contains(v.Cases[8].RejectReason, "over_cap") {
		t.Errorf("the ninth case must be over the cap (DEC-043): %+v", v.Cases[8])
	}
	if v.Adequacy.Accepted != 8 || v.Adequacy.Rejected != 1 {
		t.Errorf("adequacy = %+v", v.Adequacy)
	}
	if len(v.Accepted()) != MaxCases {
		t.Errorf("Accepted() = %d, want %d", len(v.Accepted()), MaxCases)
	}
}

// ---- varied: the trial decides, R3.5 ------------------------------------------------------

func TestValidateCases_VariedIsDecidedFromTheCapturedRequestNotTheAgentsFlag(t *testing.T) {
	sameAsCaptured := func(id string) obj { // the captured request, with other key order and spacing
		return pcase(id, "invalid_installments", payment("cus_a", 1000, "USD", 0), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0))
	}
	t.Run("the captured request is not varied, whatever the agent says", func(t *testing.T) {
		c := sameAsCaptured("P1")
		c["varies_from_capture"] = true
		v := validate(t, c)
		if got := wantAccepted(t, v, "P1"); got.Varied {
			t.Error("a copy of the captured request must not count as varied")
		}
		if v.Adequacy.Varied != 0 {
			t.Errorf("Varied = %d", v.Adequacy.Varied)
		}
	})
	t.Run("the same request with the keys in another order is still the captured one", func(t *testing.T) {
		c := sameAsCaptured("P1")
		lastRequest(c)["body"] = json.RawMessage(`{"installments":0,"currency":"USD","amount":1000,"customer_id":"cus_a"}`)
		if got := wantAccepted(t, validate(t, c), "P1"); got.Varied {
			t.Error("key order must not make a request varied")
		}
	})
	t.Run("a different value is varied, whatever the agent says", func(t *testing.T) {
		c := invalidInstallments("P1", -1)
		c["varies_from_capture"] = false
		if got := wantAccepted(t, validate(t, c), "P1"); !got.Varied {
			t.Error("a different installments value must count as varied")
		}
	})
	t.Run("a different amount alone is varied", func(t *testing.T) {
		c := pcase("P1", "invalid_installments", payment("cus_a", 1001, "USD", 0), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0))
		if got := wantAccepted(t, validate(t, c), "P1"); !got.Varied {
			t.Error("a different amount must count as varied")
		}
	})
	t.Run("a raw body is varied", func(t *testing.T) {
		if got := wantAccepted(t, validate(t, malformed("P1")), "P1"); !got.Varied {
			t.Error("a raw body can never equal the captured JSON body")
		}
	})
	t.Run("for a multi-step case the last step is compared", func(t *testing.T) {
		c := sameAsCaptured("P1")
		c["steps"] = []any{obj{"request": obj{"method": "POST", "path": "/api/payments", "body": payment("cus_a", 5000, "USD", 3)}}, lastStep(c)}
		if got := wantAccepted(t, validate(t, c), "P1"); got.Varied {
			t.Error("the last step is the captured request, so the case is not varied")
		}
	})
	t.Run("the stored case carries the trial's decision, not the agent's claim", func(t *testing.T) {
		c := sameAsCaptured("P1")
		c["varies_from_capture"] = true
		got := wantAccepted(t, validate(t, c), "P1")
		var stored struct {
			Varies bool `json:"varies_from_capture"`
		}
		if err := json.Unmarshal(got.Stored, &stored); err != nil || stored.Varies {
			t.Errorf("stored varies_from_capture = %v (%v): the trial's decision is false", stored.Varies, err)
		}
	})
	t.Run("a rejected case is stored as received", func(t *testing.T) {
		c := validCase("P1", 5000, 3)
		c["contract_rule"] = "no_such_rule"
		v := validate(t, c)
		if string(v.Cases[0].Stored) != string(js(c)) {
			t.Errorf("stored = %s, want the case as received", v.Cases[0].Stored)
		}
	})
}

// ---- adequacy through ValidateCases: the boundaries of §33.5 ------------------------------

func TestValidateCases_AdequacyBoundaries(t *testing.T) {
	valid := func(n int) []obj {
		var out []obj
		for i := 0; i < n; i++ {
			out = append(out, validCase("V"+string(rune('a'+i)), 5000+i, 3))
		}
		return out
	}
	invalid := func(n int) []obj {
		var out []obj
		for i := 0; i < n; i++ {
			out = append(out, invalidInstallments("I"+string(rune('a'+i)), -1-i))
		}
		return out
	}
	copies := func(n int) []obj { // not varied: the captured request again
		var out []obj
		for i := 0; i < n; i++ {
			out = append(out, pcase("C"+string(rune('a'+i)), "invalid_installments", payment("cus_a", 1000, "USD", 0), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0)))
		}
		return out
	}
	// rename ids to P<n>, the only form the schema accepts
	renumber := func(cs []obj) []obj {
		for i, c := range cs {
			c["case_id"] = "P" + string(rune('1'+i))
		}
		return cs
	}
	tests := []struct {
		name  string
		cases []obj
		want  judge.CheckState
		adeq  judge.Adequacy
	}{
		{"3 and 3", renumber(append(valid(3), invalid(3)...)), judge.Pass, judge.Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 6}},
		{"2 valid and 4 invalid", renumber(append(valid(2), invalid(4)...)), judge.Missing, judge.Adequacy{Accepted: 6, Valid: 2, Invalid: 4, Varied: 6}},
		{"4 valid and 2 invalid", renumber(append(valid(4), invalid(2)...)), judge.Missing, judge.Adequacy{Accepted: 6, Valid: 4, Invalid: 2, Varied: 6}},
		{"3 and 2: 5 in total", renumber(append(valid(3), invalid(2)...)), judge.Missing, judge.Adequacy{Accepted: 5, Valid: 3, Invalid: 2, Varied: 5}},
		{"4 and 4: 8 in total", renumber(append(valid(4), invalid(4)...)), judge.Pass, judge.Adequacy{Accepted: 8, Valid: 4, Invalid: 4, Varied: 8}},
		{"5 valid and 4 invalid: the cap alternates, so 4 and 4 are kept (DEC-043)", renumber(append(valid(5), invalid(4)...)), judge.Pass, judge.Adequacy{Accepted: 8, Valid: 4, Invalid: 4, Varied: 8, Rejected: 1}},
		{"half varied: 3 of 6", renumber(append(append(valid(3), invalid(0)...), copies(3)...)), judge.Pass, judge.Adequacy{Accepted: 6, Valid: 3, Invalid: 3, Varied: 3}},
		{"under half varied: 2 of 6", renumber(append(append(valid(2), copies(4)...), invalid(0)...)), judge.Missing, judge.Adequacy{}},
		{"nothing accepted", nil, judge.Missing, judge.Adequacy{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := validate(t, tc.cases...)
			if tc.adeq != (judge.Adequacy{}) && v.Adequacy != tc.adeq {
				t.Errorf("adequacy = %+v, want %+v", v.Adequacy, tc.adeq)
			}
			if got := judge.AdequacyState(v.Adequacy); got != tc.want {
				t.Errorf("AdequacyState(%+v) = %q, want %q", v.Adequacy, got, tc.want)
			}
		})
	}
}
