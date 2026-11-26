package judge

// Spec task 2b: the Judge paths the golden suite does not reach. Every expected result here is
// the business contract's: status set, error code, row effects, outbound calls and response
// fields of the named rule, and the rule order of the contract file. Where the design says
// nothing, there is no test: see the questions in docs/KIRO_STATUS.md.

import (
	"encoding/json"
	"slices"
	"testing"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

// ---- builders (new file; the existing builders are untouched) -----------------------------

// stepFrom builds one observed step: the clone before, the clone after the optional mutation,
// and the gateway calls the strict mock recorded.
func stepFrom(before inspector.Snapshot, mutate func(*inspector.Snapshot), id, path, body string, status int, resp string, counts map[string]int) replayengine.StepOutcome {
	after := cloneSnap(before)
	if mutate != nil {
		mutate(&after)
	}
	diff, err := inspector.Compare(before, after)
	if err != nil {
		panic(err)
	}
	req := runnerapi.RequestSpec{Method: "POST", Path: path, Body: json.RawMessage(body), RequestID: "req_" + id}
	return replayengine.StepOutcome{
		ID:          id,
		Request:     req,
		Observation: runnerapi.Observation{RequestID: req.RequestID, Transport: "response", Status: status, Body: resp},
		DB:          &replayengine.DBObservation{Before: before, After: after, Diff: diff},
		Mocks:       recording(counts, nil),
	}
}

func outcomeOf(steps ...replayengine.StepOutcome) O {
	return O{
		Image:    sandbox.Image{Tag: "tm-candidate:test"},
		Steps:    steps,
		AppState: sandbox.ContainerState{Running: true, Status: "running"},
		Mocks:    steps[len(steps)-1].Mocks,
		Host:     sandbox.HostReport{Running: true, Samples: 6, Status: "running"},
	}
}

func evalOne(c *Contract, rule string, o O) runEval {
	return newEvaluator(c).evalRun(Case{CaseID: "X1", ContractRule: rule}, Run{Suite: SuiteAdversarial, CaseID: "X1", Repeat: 1, Outcome: o})
}

func hasKind(re runEval, kind string) bool {
	return slices.ContainsFunc(re.fails, func(f Failure) bool { return f.Kind == kind })
}

func rawBody(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func db(mutate func(*inspector.Snapshot)) inspector.Snapshot {
	s := cloneSnap(baseDB())
	if mutate != nil {
		mutate(&s)
	}
	return s
}

// ---- 2b.1: rules that read the fixture state ----------------------------------------------

type stateRule struct {
	name   string
	rule   string
	setup  func(*inspector.Snapshot)
	body   string
	status []int // every status the contract allows; each must pass
	code   string
	resp   string // used when the rule has no error code
	fields bool   // the rule requires response fields
}

func stateRules() []stateRule {
	pay1 := map[string]any{"customer_id": "cus_a", "amount": 5000, "currency": "USD", "installments": 1, "idempotency_key": "key_pay_1"}
	conflict := map[string]any{"customer_id": "cus_a", "amount": 6000, "currency": "USD", "installments": 1, "idempotency_key": "key_pay_1"}
	return []stateRule{
		{name: "customer_closed", rule: "customer_closed", status: []int{403, 422}, code: "CUSTOMER_CLOSED",
			setup: func(s *inspector.Snapshot) { setCol(s, "customers", "cus_a", "status", "closed") },
			body:  payBody("cus_a", 5000, "USD", 3)},
		{name: "currency_mismatch", rule: "currency_mismatch", status: []int{422}, code: "CURRENCY_MISMATCH",
			body: payBody("cus_a", 5000, "EUR", 3)},
		{name: "insufficient_funds", rule: "insufficient_funds", status: []int{402, 422}, code: "INSUFFICIENT_FUNDS",
			body: payBody("cus_b", 60000, "USD", 2)}, // acc_b holds 50000
		{name: "entity_missing customer", rule: "customer_not_found", status: []int{404}, code: "CUSTOMER_NOT_FOUND",
			body: payBody("cus_zzz", 5000, "USD", 3)},
		{name: "entity_missing account", rule: "account_not_found", status: []int{404, 422}, code: "ACCOUNT_NOT_FOUND",
			setup: func(s *inspector.Snapshot) {
				addRow(s, "customers", inspector.Row{"id": "cus_c", "name": "C", "status": "active"})
			},
			body: payBody("cus_c", 5000, "USD", 3)},
		{name: "idempotency_conflict", rule: "idempotency_conflict", status: []int{409}, code: "IDEMPOTENCY_CONFLICT",
			body: rawBody(conflict)},
		{name: "idempotency_replay", rule: "idempotency_replay", status: []int{200}, resp: payResp(5000, 1), fields: true,
			body: rawBody(pay1)},
	}
}

func (r stateRule) outcome(status int, resp string, mutate func(*inspector.Snapshot), counts map[string]int) O {
	if resp == "" {
		resp = r.resp
		if r.code != "" {
			resp = errBody(r.code)
		}
	}
	return outcomeOf(stepFrom(db(r.setup), mutate, "s1", "/api/payments", r.body, status, resp, counts))
}

func TestCoverage_StateRules_CorrectBehaviourPasses(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	for _, tc := range stateRules() {
		for _, status := range tc.status {
			t.Run(tc.name, func(t *testing.T) {
				re := evalOne(c, tc.rule, tc.outcome(status, "", nil, nil))
				if re.state != Pass {
					t.Errorf("status %d: state = %s, failures %+v", status, re.state, re.fails)
				}
			})
		}
	}
}

func TestCoverage_StateRules_EveryDeviationIsCaught(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	for _, tc := range stateRules() {
		ok := tc.status[0]
		t.Run(tc.name+": a status the contract does not allow", func(t *testing.T) {
			re := evalOne(c, tc.rule, tc.outcome(201, "", nil, nil))
			if re.state != Fail || !hasKind(re, "status") {
				t.Errorf("state = %s, failures %+v", re.state, re.fails)
			}
		})
		t.Run(tc.name+": money moved", func(t *testing.T) {
			re := evalOne(c, tc.rule, tc.outcome(ok, "", func(s *inspector.Snapshot) { addInt(s, "accounts", "acc_a", "balance", -5000) }, nil))
			if re.state != Fail || !hasKind(re, "row_effects") {
				t.Errorf("state = %s, failures %+v", re.state, re.fails)
			}
		})
		t.Run(tc.name+": the gateway was charged", func(t *testing.T) {
			re := evalOne(c, tc.rule, tc.outcome(ok, "", nil, map[string]int{"payment_gateway.charge": 1}))
			if re.state != Fail || !hasKind(re, "outbound_calls") {
				t.Errorf("state = %s, failures %+v", re.state, re.fails)
			}
		})
		if tc.code != "" {
			t.Run(tc.name+": wrong error code", func(t *testing.T) {
				re := evalOne(c, tc.rule, tc.outcome(ok, errBody("SOMETHING_ELSE"), nil, nil))
				if re.state != Fail || !hasKind(re, "error_code") {
					t.Errorf("state = %s, failures %+v", re.state, re.fails)
				}
			})
		}
		if tc.fields {
			t.Run(tc.name+": required response field absent", func(t *testing.T) {
				re := evalOne(c, tc.rule, tc.outcome(ok, `{"payment_id":"pay_1"}`, nil, nil))
				if re.state != Fail || !hasKind(re, "required_field") {
					t.Errorf("state = %s, failures %+v", re.state, re.fails)
				}
			})
		}
		t.Run(tc.name+": the case names another rule than the request selects", func(t *testing.T) {
			re := evalOne(c, "valid_payment", tc.outcome(ok, "", nil, nil))
			if re.state != Errored || !hasKind(re, "precondition") {
				t.Errorf("state = %s, failures %+v (a mislabeled case must be ERROR, never FAIL)", re.state, re.fails)
			}
		})
		t.Run(tc.name+": no DB observation means the rule cannot be chosen", func(t *testing.T) {
			o := tc.outcome(ok, "", nil, nil)
			last(&o).DB = nil
			re := evalOne(c, tc.rule, o)
			if re.state != Missing {
				t.Errorf("state = %s, failures %+v", re.state, re.fails)
			}
		})
	}
}

// Rule order is the contract file's order, so a request that breaks two rules gets the first.
func TestCoverage_RuleSelection_FollowsTheContractOrder(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	select1 := func(t *testing.T, before inspector.Snapshot, body string) string {
		t.Helper()
		step := stepFrom(before, nil, "s1", "/api/payments", body, 200, "{}", nil)
		r, err := newEvaluator(c).ruleFor(newReqCtx(c, step))
		if err != nil {
			t.Fatalf("ruleFor: %v", err)
		}
		return r.ID
	}
	closed := db(func(s *inspector.Snapshot) { setCol(s, "customers", "cus_a", "status", "closed") })
	tests := []struct {
		name   string
		before inspector.Snapshot
		body   string
		want   string
	}{
		{"closed and wrong currency: closed is listed first", closed, payBody("cus_a", 5000, "EUR", 3), "customer_closed"},
		{"wrong currency and no funds: currency is listed first", db(nil), payBody("cus_b", 60000, "EUR", 2), "currency_mismatch"},
		{"a field error is decided before any state rule", closed, payBody("cus_a", 5000, "USD", 0), "invalid_installments"},
		{"missing customer is decided before the missing account", db(nil), payBody("cus_zzz", 5000, "USD", 3), "customer_not_found"},
		{"conflict is listed before replay", db(nil), rawBody(map[string]any{"customer_id": "cus_a", "amount": 4999, "currency": "USD", "installments": 1, "idempotency_key": "key_pay_1"}), "idempotency_conflict"},
		{"a fresh key is a normal payment", db(nil), rawBody(map[string]any{"customer_id": "cus_a", "amount": 5000, "currency": "USD", "installments": 1, "idempotency_key": "brand_new"}), "valid_payment"},
		{"an empty key is a field error", db(nil), rawBody(map[string]any{"customer_id": "cus_a", "amount": 5000, "currency": "USD", "installments": 1, "idempotency_key": ""}), "invalid_idempotency_key"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := select1(t, tc.before, tc.body); got != tc.want {
				t.Errorf("rule = %s, want %s", got, tc.want)
			}
		})
	}
	t.Run("a stateless rule is chosen without the DB, a state rule is not", func(t *testing.T) {
		step := stepFrom(db(nil), nil, "s1", "/api/payments", payBody("cus_a", 5000, "USD", 0), 422, "{}", nil)
		step.DB = nil
		r, err := newEvaluator(c).ruleFor(newReqCtx(c, step))
		if err != nil || r.ID != "invalid_installments" {
			t.Errorf("stateless: rule = %v, err = %v", r, err)
		}
		step = stepFrom(db(nil), nil, "s1", "/api/payments", payBody("cus_a", 5000, "USD", 3), 201, "{}", nil)
		step.DB = nil
		if _, err := newEvaluator(c).ruleFor(newReqCtx(c, step)); err == nil {
			t.Error("a state rule was chosen without the DB observation")
		}
	})
}

// The refund contract's state rules, chosen from the payment row and its refunds.
func TestCoverage_RefundRuleSelection(t *testing.T) {
	c := contractFile(t, "payments-refund.yaml")
	tests := []struct {
		name, pay, body, want string
		before                inspector.Snapshot
	}{
		{"exactly the remaining amount is valid", "pay_1", `{"amount":5000}`, "valid_refund", db(nil)},
		{"one more than remaining", "pay_1", `{"amount":5001}`, "refund_exceeds_remaining", db(nil)},
		{"a partial refund earlier shrinks what is left", "pay_1", `{"amount":4001}`, "refund_exceeds_remaining",
			db(func(s *inspector.Snapshot) {
				addRow(s, "refunds", inspector.Row{"id": "ref_9", "payment_id": "pay_1", "amount": n(1000)})
			})},
		{"the payment is fully refunded", "pay_2", `{"amount":1}`, "already_fully_refunded", db(nil)},
		{"unknown payment", "pay_nope", `{"amount":1}`, "payment_not_found", db(nil)},
		{"malformed body wins over an unknown payment", "pay_nope", `{bad`, "malformed_json", db(nil)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			step := stepFrom(tc.before, nil, "s1", "/api/payments/"+tc.pay+"/refund", "{}", 200, "{}", nil)
			step.Request.Body = nil
			step.Request.RawBody = &tc.body
			r, err := newEvaluator(c).ruleFor(newReqCtx(c, step))
			if err != nil || r.ID != tc.want {
				t.Errorf("rule = %v, err = %v, want %s", r, err, tc.want)
			}
		})
	}
}

// One end-to-end run through Evaluate: a state-dependent adversarial case inside the real
// world. A correct fix keeps PROVEN; a charge on a closed customer is GUILTY.
func TestCoverage_StateRuleInsideEvaluate(t *testing.T) {
	closed := stateRules()[0]
	inject := func(in *Input, o func() O) {
		for i := range in.Cases {
			if in.Cases[i].CaseID == "P4" {
				in.Cases[i].ContractRule = closed.rule
				in.Cases[i].Expect.AllowedStatus = []int{403} // the case's own expectation, to match the contract's 403
			}
		}
		patchRuns(in, inCase("P4"), func(out *O) { *out = o() })
	}
	t.Run("correct", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			inject(in, func() O { return closed.outcome(403, "", nil, nil) })
		})
		wantVerdict(t, r, Proven)
		wantCase(t, r, "P4", Pass)
	})
	t.Run("a patch that charges a closed customer", func(t *testing.T) {
		r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
			inject(in, func() O {
				return closed.outcome(201, payResp(5000, 3), applyPayment("cus_a", 5000, 3), map[string]int{"payment_gateway.charge": 1})
			})
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "P4", "status")
		wantFailure(t, r, "P4", "row_effects")
		wantFailure(t, r, "P4", "outbound_calls")
	})
}

// ---- 2b.2: $saved and multi-step cases ----------------------------------------------------

func TestCoverage_SavedExpressions(t *testing.T) {
	step := replayengine.StepOutcome{Saved: map[string]string{"pay": "pay_new"}, Request: runnerapi.RequestSpec{Body: json.RawMessage(`{"amount":100}`)}}
	ctx := newReqCtx(contractFile(t, "payments-refund.yaml"), step)
	if v, err := ctx.resolve("$saved.pay"); err != nil || v != "pay_new" {
		t.Errorf("$saved.pay = %v, %v", v, err)
	}
	for _, expr := range []string{"$saved.nothing", "$saved", "$unknown.x", "$payment.customer_id", "$path.id"} {
		if v, err := ctx.resolve(expr); err == nil {
			t.Errorf("%s resolved to %v, want an error (an unresolvable expression is ERROR, never a pass)", expr, v)
		}
	}
	if v, err := ctx.resolve("CAPTURED"); err != nil || v != "CAPTURED" {
		t.Errorf("a literal must stay a literal: %v, %v", v, err)
	}
	// delta signs from the contract: "+$request.amount" and "-$request.amount"
	if d, err := ctx.resolveDelta("+$request.amount"); err != nil || d != 100 {
		t.Errorf("+$request.amount = %d, %v", d, err)
	}
	if d, err := ctx.resolveDelta("-$request.amount"); err != nil || d != -100 {
		t.Errorf("-$request.amount = %d, %v", d, err)
	}
}

// The contract schema says where/values "may reference $request.<field> or $saved.<var>". The
// shipped contracts do not use $saved, so this inline contract only checks the mechanism.
func TestCoverage_SavedInARowEffect(t *testing.T) {
	c, err := ParseContract([]byte(`
route: POST /api/things
contract_version: 1
description: inline, for the $saved mechanism only
input_schema: {type: object}
inspected_tables: [refunds]
rules:
  - id: otherwise_rule
    description: x
    when: {otherwise: true}
    expect:
      allowed_status: [201]
      row_effects:
        refunds: {inserted: 1, values: {payment_id: $saved.pay}}
      outbound_calls: {}
invariants: []
`))
	if err != nil {
		t.Fatal(err)
	}
	mk := func(saved map[string]string, id string) runEval {
		step := stepFrom(db(nil), func(s *inspector.Snapshot) {
			addRow(s, "refunds", inspector.Row{"id": "ref_n", "payment_id": id, "amount": n(1)})
		}, "s1", "/api/things", `{}`, 201, `{}`, nil)
		step.Saved = saved
		return evalOne(c, "otherwise_rule", outcomeOf(step))
	}
	if re := mk(map[string]string{"pay": "pay_new"}, "pay_new"); re.state != Pass {
		t.Errorf("matching saved value: state %s, %+v", re.state, re.fails)
	}
	if re := mk(map[string]string{"pay": "pay_new"}, "pay_other"); re.state != Fail || !hasKind(re, "row_effects") {
		t.Errorf("other value: state %s, %+v", re.state, re.fails)
	}
	if re := mk(nil, "pay_new"); re.state != Errored {
		t.Errorf("variable never saved: state %s, %+v (want ERROR)", re.state, re.fails)
	}
}

// multiStep is "create a payment, then refund it": the second step names the payment through a
// variable saved from the first. Expectations apply to the last step (case-suite schema).
func multiStep(refundStatus int, refundResp string, mutateRefund func(*inspector.Snapshot), refundCalls map[string]int) O {
	s1 := stepFrom(db(nil), applyPayment("cus_a", 5000, 1), "s1", "/api/payments", payBody("cus_a", 5000, "USD", 1), 201, payResp(5000, 1),
		map[string]int{"payment_gateway.charge": 1})
	s1.Saved = map[string]string{"pay": "pay_new"}
	after1 := s1.DB.After
	s2 := stepFrom(after1, mutateRefund, "s2", "/api/payments/pay_new/refund", `{"amount":1000}`, refundStatus, refundResp, refundCalls)
	return outcomeOf(s1, s2)
}

func applyRefundNew(cus, pay string, amount int64) func(*inspector.Snapshot) {
	return func(s *inspector.Snapshot) {
		addInt(s, "accounts", accountOf(cus), "balance", amount)
		addRow(s, "refunds", inspector.Row{"id": "ref_new", "payment_id": pay, "amount": n(amount)})
		addRow(s, "ledger_entries", ledger("ln3", "refund", "ref_new", "customer:"+cus, amount))
		addRow(s, "ledger_entries", ledger("ln4", "refund", "ref_new", "merchant", -amount))
	}
}

func TestCoverage_MultiStep_ExpectationsApplyToTheLastStep(t *testing.T) {
	refund := contractFile(t, "payments-refund.yaml")
	good := multiStep(201, refundResp("pay_new", 1000), applyRefundNew("cus_a", "pay_new", 1000), map[string]int{"payment_gateway.refund": 1})
	t.Run("the second step is judged against the refund contract", func(t *testing.T) {
		re := evalOne(refund, "valid_refund", good)
		if re.state != Pass {
			t.Errorf("state = %s, %+v", re.state, re.fails)
		}
	})
	t.Run("the payment made in step 1 is part of the state before step 2", func(t *testing.T) {
		// $payment.customer_id comes from the payments row created by step 1.
		bad := multiStep(201, refundResp("pay_new", 1000), applyRefundNew("cus_b", "pay_new", 1000), map[string]int{"payment_gateway.refund": 1})
		re := evalOne(refund, "valid_refund", bad)
		if re.state != Fail || !hasKind(re, "row_effects") {
			t.Errorf("a refund credited to the wrong customer: state = %s, %+v", re.state, re.fails)
		}
	})
	t.Run("a failure in the last step fails the case", func(t *testing.T) {
		re := evalOne(refund, "valid_refund", multiStep(500, `{"error":"panic"}`, nil, nil))
		if re.state != Fail || !hasKind(re, "status") {
			t.Errorf("state = %s, %+v", re.state, re.fails)
		}
	})
	t.Run("the first step's own rows are not charged to the last step", func(t *testing.T) {
		// Step 1 inserts a payment and ledger rows; the refund contract says payments are
		// unchanged, which holds because only step 2's diff is judged.
		re := evalOne(refund, "valid_refund", good)
		if hasKind(re, "row_effects") {
			t.Errorf("step 1's diff leaked into step 2: %+v", re.fails)
		}
	})
	t.Run("a scenario that stopped early is MISSING evidence", func(t *testing.T) {
		o := good
		o.Incomplete = "variable pay could not be saved"
		if re := evalOne(refund, "valid_refund", o); re.state != Missing {
			t.Errorf("state = %s, %+v", re.state, re.fails)
		}
	})
	t.Run("no step at all is MISSING evidence", func(t *testing.T) {
		if re := evalOne(refund, "valid_refund", O{}); re.state != Missing {
			t.Errorf("state = %s, %+v", re.state, re.fails)
		}
	})
	t.Run("through Evaluate, three repeats of a multi-step case", func(t *testing.T) {
		r := evaluateWorld(t, refundWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P1"), func(o *O) { *o = good })
		})
		wantVerdict(t, r, Proven)
		wantCase(t, r, "P1", Pass)
		r = evaluateWorld(t, refundWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P1"), func(o *O) { *o = multiStep(403, errBody("FORBIDDEN"), nil, nil) })
		})
		wantVerdict(t, r, Guilty)
		wantFailure(t, r, "P1", "status")
	})
}

func TestCoverage_ClassOf(t *testing.T) {
	healthy := outcomeOf(stepFrom(db(nil), nil, "s1", "/api/payments", payBody("cus_a", 5000, "USD", 0), 422, errBody("INVALID_INSTALLMENTS"), nil))
	tests := []struct {
		name   string
		mutate func(*O)
		want   string
	}{
		{"a normal response", func(*O) {}, "HTTP_422"},
		{"timeout", func(o *O) { timedOut(o) }, "TIMEOUT"},
		{"oom kill", func(o *O) { o.Host.OOMKilled = true }, "RESOURCE_KILLED"},
		{"container not running", func(o *O) { o.AppState.Running = false }, "PROCESS_CRASH"},
		{"transport failure", func(o *O) { last(o).Observation.Transport = "transport_failure" }, "TRANSPORT_FAILURE"},
		{"app events are never read", func(o *O) {
			last(o).Observation.AppEvents = []json.RawMessage{json.RawMessage(`{"type":"HTTP_200"}`)}
		}, "HTTP_422"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := healthy
			o.Steps = slices.Clone(healthy.Steps)
			tc.mutate(&o)
			if got := ClassOf(o); got != tc.want {
				t.Errorf("ClassOf = %s, want %s", got, tc.want)
			}
		})
	}
	if got := ClassOf(O{}); got != "NO_RESPONSE" {
		t.Errorf("no step: %s", got)
	}
}
