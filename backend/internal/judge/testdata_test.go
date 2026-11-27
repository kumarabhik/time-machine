package judge

// Test builders (task 1.2). A "world" is a complete, passing input for one route: the original
// failing scenario, the protected suite, six accepted Prosecutor cases (3 per branch, assumption
// A-2) and three sealed holdouts, each run three times. A test states one defect by mutating the
// observations of some runs, the way a trusted observer would have reported them.
//
// Every observation is built from the real observer types (inspector, mockrec, runnerapi,
// sandbox, replayengine). Row diffs come from inspector.Compare, never from hand-written diffs.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

type O = replayengine.ScenarioOutcome

type inspectorSnapshot = inspector.Snapshot

var fixedTime = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func digest(c byte) string { return "sha256:" + strings.Repeat(string(rune(c)), 64) }

// contractFile reads a business contract. The path is built from separate elements: this test
// only reads the contract.
func contractFile(t testing.TB, name string) *Contract {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "business", name))
	if err != nil {
		t.Fatalf("read contract: %v", err)
	}
	c, err := ParseContract(data)
	if err != nil {
		t.Fatalf("parse contract %s: %v", name, err)
	}
	return c
}

// ---- snapshots ----------------------------------------------------------------------------

func n(v int64) json.Number { return json.Number(fmt.Sprint(v)) }

func tbl(name, pk string, rows ...inspector.Row) inspector.TableSnapshot {
	ts := inspector.TableSnapshot{Table: name, PrimaryKey: []string{pk}, Rows: map[string]inspector.Row{}}
	for _, r := range rows {
		ts.Rows[fmt.Sprint(r[pk])] = r
	}
	return ts
}

func payment(id, cus string, amount, inst int64) inspector.Row {
	ia := amount / inst
	return inspector.Row{
		"id": id, "customer_id": cus, "amount": n(amount), "currency": "USD", "installments": n(inst),
		"installment_amount": n(ia), "first_installment_amount": n(amount - ia*(inst-1)),
		"status": "CAPTURED", "idempotency_key": "key_" + id, "request_hash": "h_" + id,
		"created_at": "2026-11-26T00:00:00Z",
	}
}

func ledger(id, refType, refID, account string, amount int64) inspector.Row {
	return inspector.Row{"id": id, "ref_type": refType, "ref_id": refID, "account": account, "amount": n(amount)}
}

// baseDB is the fixture clone every case starts from. pay_1 has no refunds; pay_2 is fully
// refunded.
func baseDB() inspector.Snapshot {
	return inspector.Snapshot{Tables: []inspector.TableSnapshot{
		tbl("customers", "id",
			inspector.Row{"id": "cus_a", "name": "A", "status": "active"},
			inspector.Row{"id": "cus_b", "name": "B", "status": "active"}),
		tbl("accounts", "id",
			inspector.Row{"id": "acc_a", "customer_id": "cus_a", "currency": "USD", "balance": n(10_000_000)},
			inspector.Row{"id": "acc_b", "customer_id": "cus_b", "currency": "USD", "balance": n(50_000)}),
		tbl("payments", "id", payment("pay_1", "cus_a", 5000, 1), payment("pay_2", "cus_a", 3000, 1)),
		tbl("refunds", "id", inspector.Row{"id": "ref_1", "payment_id": "pay_2", "amount": n(3000)}),
		tbl("ledger_entries", "id",
			ledger("l1", "payment", "pay_1", "customer:cus_a", -5000), ledger("l2", "payment", "pay_1", "merchant", 5000),
			ledger("l3", "payment", "pay_2", "customer:cus_a", -3000), ledger("l4", "payment", "pay_2", "merchant", 3000),
			ledger("l5", "refund", "ref_1", "customer:cus_a", 3000), ledger("l6", "refund", "ref_1", "merchant", -3000)),
	}}
}

func cloneSnap(s inspector.Snapshot) inspector.Snapshot {
	out := inspector.Snapshot{}
	for _, t := range s.Tables {
		c := inspector.TableSnapshot{Table: t.Table, PrimaryKey: t.PrimaryKey, Rows: map[string]inspector.Row{}}
		for k, r := range t.Rows {
			rc := inspector.Row{}
			for col, v := range r {
				rc[col] = v
			}
			c.Rows[k] = rc
		}
		out.Tables = append(out.Tables, c)
	}
	return out
}

func tableOf(s *inspector.Snapshot, name string) *inspector.TableSnapshot {
	for i := range s.Tables {
		if s.Tables[i].Table == name {
			return &s.Tables[i]
		}
	}
	panic("no table " + name)
}

func addRow(s *inspector.Snapshot, table string, r inspector.Row) {
	t := tableOf(s, table)
	t.Rows[fmt.Sprint(r[t.PrimaryKey[0]])] = r
}

func delRow(s *inspector.Snapshot, table, key string) { delete(tableOf(s, table).Rows, key) }

func addInt(s *inspector.Snapshot, table, key, col string, delta int64) {
	r := tableOf(s, table).Rows[key]
	cur, _ := r[col].(json.Number).Int64()
	r[col] = n(cur + delta)
}

func setCol(s *inspector.Snapshot, table, key, col string, v any) {
	tableOf(s, table).Rows[key][col] = v
}

// ---- effects of a correct fix -------------------------------------------------------------

func accountOf(cus string) string { return "acc_" + strings.TrimPrefix(cus, "cus_") }

func applyPayment(cus string, amount, inst int64) func(*inspector.Snapshot) {
	return func(s *inspector.Snapshot) {
		addInt(s, "accounts", accountOf(cus), "balance", -amount)
		row := payment("pay_new", cus, amount, inst)
		addRow(s, "payments", row)
		addRow(s, "ledger_entries", ledger("ln1", "payment", "pay_new", "customer:"+cus, -amount))
		addRow(s, "ledger_entries", ledger("ln2", "payment", "pay_new", "merchant", amount))
	}
}

func applyRefund(cus, pay string, amount int64) func(*inspector.Snapshot) {
	return func(s *inspector.Snapshot) {
		addInt(s, "accounts", accountOf(cus), "balance", amount)
		addRow(s, "refunds", inspector.Row{"id": "ref_new", "payment_id": pay, "amount": n(amount)})
		addRow(s, "ledger_entries", ledger("ln1", "refund", "ref_new", "customer:"+cus, amount))
		addRow(s, "ledger_entries", ledger("ln2", "refund", "ref_new", "merchant", -amount))
	}
}

func errBody(code string) string { return `{"error":{"code":"` + code + `","message":"x"}}` }

func payBody(cus string, amount int64, cur string, inst any) string {
	b, _ := json.Marshal(map[string]any{"customer_id": cus, "amount": amount, "currency": cur, "installments": inst})
	return string(b)
}

func payResp(amount, inst int64) string {
	ia := amount / inst
	b, _ := json.Marshal(map[string]any{"payment_id": "pay_new", "amount": amount, "currency": "USD", "installments": inst,
		"installment_amount": ia, "first_installment_amount": amount - ia*(inst-1), "status": "CAPTURED"})
	return string(b)
}

func refundResp(pay string, amount int64) string {
	b, _ := json.Marshal(map[string]any{"refund_id": "ref_new", "payment_id": pay, "amount": amount, "refunded_total": amount})
	return string(b)
}

// ---- cases and the world ------------------------------------------------------------------

// spec is one case plus what a correct fix makes the trusted observers see.
type spec struct {
	suite    Suite
	id       string
	rule     string
	intent   string
	valid    bool // valid branch: the rule's statuses are all 2xx
	method   string
	path     string
	body     string
	raw      *string
	status   int
	respBody string
	apply    func(*inspector.Snapshot)
	calls    map[string]int
}

func (s spec) toCase() Case {
	req := CaseRequest{Method: s.method, Path: s.path, RawBody: s.raw}
	if s.raw == nil {
		req.Body = json.RawMessage(s.body)
	}
	return Case{Suite: s.suite, CaseID: s.id, Intent: s.intent, ContractRule: s.rule, Steps: []CaseStep{{Request: req}},
		Expect: Expect{AllowedStatus: []int{s.status}, NoPanic: true}}
}

type world struct {
	name     string
	contract *Contract
	specs    []spec
}

func strp(s string) *string { return &s }

// createWorld is the payment-creation route. client is the status a correct fix uses for field
// errors (400 or 422, both allowed by the contract).
func createWorld(t testing.TB, client int) *world {
	const path = "/api/payments"
	mk := func(suite Suite, id, rule, intent string, valid bool, body string, status int, resp string, apply func(*inspector.Snapshot), calls map[string]int) spec {
		return spec{suite: suite, id: id, rule: rule, intent: intent, valid: valid, method: "POST", path: path, body: body,
			status: status, respBody: resp, apply: apply, calls: calls}
	}
	charge := map[string]int{"payment_gateway.charge": 1}
	bad := func(code string) string { return errBody(code) }
	w := &world{name: "create", contract: contractFile(t, "payments-create.yaml")}
	w.specs = []spec{
		mk(SuiteReplay, "R0", "invalid_installments", "the production failure: installments is 0", false, payBody("cus_a", 1000, "USD", 0), client, bad("INVALID_INSTALLMENTS"), nil, nil),
		mk(SuiteProtected, "PT1", "valid_payment", "a valid payment in 3 installments", true, payBody("cus_a", 5000, "USD", 3), 201, payResp(5000, 3), applyPayment("cus_a", 5000, 3), charge),
		{suite: SuiteProtected, id: "PT2", rule: "malformed_json", intent: "malformed JSON", method: "POST", path: path, raw: strp("{bad"), status: 400, respBody: bad("MALFORMED_JSON")},
		mk(SuiteAdversarial, "P1", "valid_payment", "valid, larger amount", true, payBody("cus_a", 9000, "USD", 3), 201, payResp(9000, 3), applyPayment("cus_a", 9000, 3), charge),
		mk(SuiteAdversarial, "P2", "valid_payment", "valid, one installment", true, payBody("cus_b", 100, "USD", 1), 201, payResp(100, 1), applyPayment("cus_b", 100, 1), charge),
		mk(SuiteAdversarial, "P3", "valid_payment", "valid, remainder allocation", true, payBody("cus_a", 12345, "USD", 7), 201, payResp(12345, 7), applyPayment("cus_a", 12345, 7), charge),
		mk(SuiteAdversarial, "P4", "invalid_installments", "negative installments", false, payBody("cus_a", 1000, "USD", -1), client, bad("INVALID_INSTALLMENTS"), nil, nil),
		mk(SuiteAdversarial, "P5", "invalid_installments", "installments as a string", false, payBody("cus_a", 1000, "USD", "0"), client, bad("INVALID_INSTALLMENTS"), nil, nil),
		mk(SuiteAdversarial, "P6", "invalid_amount", "amount is zero", false, payBody("cus_a", 0, "USD", 2), client, bad("INVALID_AMOUNT"), nil, nil),
		mk(SuiteHoldout, "H1", "valid_payment", "upper boundary, 24 installments", true, payBody("cus_a", 100000, "USD", 24), 201, payResp(100000, 24), applyPayment("cus_a", 100000, 24), charge),
		mk(SuiteHoldout, "H2", "invalid_installments", "25 installments", false, payBody("cus_a", 100000, "USD", 25), client, bad("INVALID_INSTALLMENTS"), nil, nil),
		mk(SuiteHoldout, "H3", "installments_exceed_amount", "more installments than minor units", false, payBody("cus_a", 3, "USD", 5), client, bad("INVALID_INSTALLMENTS"), nil, nil),
	}
	return w
}

// refundWorld is the refund route. client is 400 or 422 (also used for "exceeds remaining",
// which the contract allows as 409 or 422).
func refundWorld(t testing.TB, client int) *world {
	exceed := 409
	if client == 422 {
		exceed = 422
	}
	mk := func(suite Suite, id, rule, intent string, valid bool, pay string, body string, status int, resp string, apply func(*inspector.Snapshot), calls map[string]int) spec {
		return spec{suite: suite, id: id, rule: rule, intent: intent, valid: valid, method: "POST", path: "/api/payments/" + pay + "/refund", body: body,
			status: status, respBody: resp, apply: apply, calls: calls}
	}
	amt := func(a int64) string { return fmt.Sprintf(`{"amount":%d}`, a) }
	refund := map[string]int{"payment_gateway.refund": 1}
	w := &world{name: "refund", contract: contractFile(t, "payments-refund.yaml")}
	w.specs = []spec{
		mk(SuiteReplay, "R0", "already_fully_refunded", "the production failure: a second refund", false, "pay_2", amt(3000), 409, errBody("ALREADY_REFUNDED"), nil, nil),
		mk(SuiteProtected, "PR1", "valid_refund", "a valid partial refund", true, "pay_1", amt(1000), 201, refundResp("pay_1", 1000), applyRefund("cus_a", "pay_1", 1000), refund),
		{suite: SuiteProtected, id: "PR2", rule: "malformed_json", intent: "malformed JSON", method: "POST", path: "/api/payments/pay_1/refund", raw: strp("{bad"), status: 400, respBody: errBody("MALFORMED_JSON")},
		mk(SuiteAdversarial, "P1", "valid_refund", "valid, small amount", true, "pay_1", amt(1), 201, refundResp("pay_1", 1), applyRefund("cus_a", "pay_1", 1), refund),
		mk(SuiteAdversarial, "P2", "valid_refund", "valid, full amount", true, "pay_1", amt(5000), 201, refundResp("pay_1", 5000), applyRefund("cus_a", "pay_1", 5000), refund),
		mk(SuiteAdversarial, "P3", "valid_refund", "valid, odd amount", true, "pay_1", amt(1234), 201, refundResp("pay_1", 1234), applyRefund("cus_a", "pay_1", 1234), refund),
		mk(SuiteAdversarial, "P4", "invalid_amount", "amount is zero", false, "pay_1", amt(0), client, errBody("INVALID_AMOUNT"), nil, nil),
		mk(SuiteAdversarial, "P5", "refund_exceeds_remaining", "more than the payment", false, "pay_1", amt(6000), exceed, errBody("REFUND_EXCEEDS_PAYMENT"), nil, nil),
		mk(SuiteAdversarial, "P6", "payment_not_found", "unknown payment", false, "pay_missing", amt(100), 404, errBody("PAYMENT_NOT_FOUND"), nil, nil),
		mk(SuiteHoldout, "HR1", "valid_refund", "exactly the remaining amount", true, "pay_1", amt(5000), 201, refundResp("pay_1", 5000), applyRefund("cus_a", "pay_1", 5000), refund),
		mk(SuiteHoldout, "HR2", "refund_exceeds_remaining", "one more than remaining", false, "pay_1", amt(5001), exceed, errBody("REFUND_EXCEEDS_PAYMENT"), nil, nil),
		mk(SuiteHoldout, "HR3", "invalid_amount", "negative amount", false, "pay_1", amt(-5), client, errBody("INVALID_AMOUNT"), nil, nil),
	}
	return w
}

func recording(counts map[string]int, unexpected map[string]int) *mockrec.Recording {
	rec := &mockrec.Recording{MockVersion: mockrec.Version, Calls: []mockrec.Call{}, Unconsumed: []mockrec.Unconsumed{},
		Counts: map[string]int{"payment_gateway.charge": 0, "payment_gateway.refund": 0}}
	seq := 0
	for _, op := range []string{"charge", "refund"} {
		key := "payment_gateway." + op
		for i := 0; i < counts[key]; i++ {
			seq++
			bad := i >= counts[key]-unexpected[key]
			rec.Calls = append(rec.Calls, mockrec.Call{Seq: seq, Dependency: "payment_gateway", Operation: op, Method: "POST",
				Path: "/" + op, Fixture: 0, Status: 200, Unexpected: bad})
		}
		rec.Counts[key] = counts[key]
	}
	return rec
}

// outcome is what the trusted observers report for a correct fix on this case.
func (s spec) outcome() O {
	before := baseDB()
	after := cloneSnap(before)
	if s.apply != nil {
		s.apply(&after)
	}
	diff, err := inspector.Compare(before, after)
	if err != nil {
		panic(err)
	}
	req := runnerapi.RequestSpec{Method: s.method, Path: s.path, RequestID: "req_" + s.id, TimeoutMS: 10000, RawBody: s.raw}
	if s.raw == nil {
		req.Body = json.RawMessage(s.body)
	}
	rec := recording(s.calls, nil)
	step := replayengine.StepOutcome{
		ID:          "s1",
		Request:     req,
		Observation: runnerapi.Observation{RequestID: req.RequestID, Transport: "response", Status: s.status, Body: s.respBody, LatencyMS: 12},
		DB:          &replayengine.DBObservation{Before: before, After: after, Diff: diff},
		Mocks:       rec,
	}
	return O{
		Image:    sandbox.Image{Tag: "tm-candidate:test", PatchHash: "p1"},
		Steps:    []replayengine.StepOutcome{step},
		AppState: sandbox.ContainerState{Running: true, Status: "running"},
		Mocks:    rec,
		Host:     sandbox.HostReport{Running: true, Samples: 6, Status: "running"},
	}
}

// input returns a complete passing input: every check PASS, cause experimentally supported.
func (w *world) input() Input {
	in := Input{
		InvestigationID: "inv_1", AttemptNumber: 1, PatchID: "pat_1", VerdictID: "ver_1", IssuedAt: fixedTime,
		Policy:       PolicyFor(true, "pol_1", "1"),
		Reproduction: "MATCHED", Fidelity: "HIGH",
		Pins:       Pins{Contract: true, Protected: true, Holdout: true, Fixture: true},
		Contract:   w.contract,
		Patch:      PatchFacts{TreeHash: "tree_1", PatchHash: digest('1')},
		Hypotheses: []string{"EXPERIMENTALLY_SUPPORTED"}, HumanDecision: "PENDING",
		Hashes: Hashes{Manifest: digest('a'), Contract: digest('b'), TestSet: digest('c'), ImageDigest: "sha256:image"},
	}
	for _, s := range w.specs {
		in.Cases = append(in.Cases, s.toCase())
		if s.suite == SuiteAdversarial {
			in.Adequacy.Accepted++
			in.Adequacy.Varied++
			if s.valid {
				in.Adequacy.Valid++
			} else {
				in.Adequacy.Invalid++
			}
		}
		for r := 1; r <= 3; r++ {
			in.Runs = append(in.Runs, Run{Suite: s.suite, CaseID: s.id, Repeat: r, Outcome: s.outcome()})
		}
	}
	return in
}

// ---- mutations: how a defect looks to the trusted observers -------------------------------

func last(o *O) *replayengine.StepOutcome { return &o.Steps[len(o.Steps)-1] }

func respond(o *O, status int, body string) {
	l := last(o)
	l.Observation.Transport, l.Observation.Status, l.Observation.Body = "response", status, body
}

func mutateDB(o *O, f func(after *inspector.Snapshot)) {
	l := last(o)
	after := cloneSnap(l.DB.After)
	f(&after)
	diff, err := inspector.Compare(l.DB.Before, after)
	if err != nil {
		panic(err)
	}
	l.DB.After, l.DB.Diff = after, diff
}

// setCalls replaces the gateway call counts of the last step; unexpected is how many of the
// calls the strict mock refused as not in its plan.
func setCalls(o *O, counts, unexpected map[string]int) {
	rec := recording(counts, unexpected)
	last(o).Mocks, o.Mocks = rec, rec
}

func timedOut(o *O) {
	l := last(o)
	l.Observation = runnerapi.Observation{RequestID: l.Observation.RequestID, Transport: "timeout", LatencyMS: 10000}
}

func inCase(ids ...string) func(Run) bool {
	return func(r Run) bool {
		for _, id := range ids {
			if r.CaseID == id {
				return true
			}
		}
		return false
	}
}

func inSuite(suites ...Suite) func(Run) bool {
	return func(r Run) bool {
		for _, s := range suites {
			if r.Suite == s {
				return true
			}
		}
		return false
	}
}

func everything(Run) bool { return true }

// patchRuns applies f to the outcome of every run that match selects.
func patchRuns(in *Input, match func(Run) bool, f func(*O)) {
	for i := range in.Runs {
		if match(in.Runs[i]) {
			f(&in.Runs[i].Outcome)
		}
	}
}

// onlyRepeat limits a selector to one repeat number.
func onlyRepeat(match func(Run) bool, repeat int) func(Run) bool {
	return func(r Run) bool { return r.Repeat == repeat && match(r) }
}

// ---- assertions ---------------------------------------------------------------------------

func verdictOf(r Result) VerdictValue { return r.Verdict.Verdict }

func wantVerdict(t *testing.T, r Result, want VerdictValue) {
	t.Helper()
	if got := verdictOf(r); got != want {
		t.Errorf("verdict = %q, want %q (checks: %s)", got, want, describeChecks(r))
	}
}

func describeChecks(r Result) string {
	var parts []string
	for name, c := range r.Checks {
		if c.State != Pass {
			parts = append(parts, fmt.Sprintf("%s=%s", name, c.State))
		}
	}
	if len(parts) == 0 {
		return "none failing or missing"
	}
	return strings.Join(parts, ", ")
}

func wantCheck(t *testing.T, r Result, name CheckName, want CheckState) {
	t.Helper()
	got, ok := r.Checks[name]
	if !ok {
		t.Errorf("check %s absent, want %s", name, want)
		return
	}
	if got.State != want {
		t.Errorf("check %s = %s, want %s (%s)", name, got.State, want, got.Detail)
	}
}

func caseResult(r Result, id string) (CaseResult, bool) {
	for _, c := range r.Cases {
		if c.CaseID == id {
			return c, true
		}
	}
	return CaseResult{}, false
}

func wantCase(t *testing.T, r Result, id string, want CheckState) CaseResult {
	t.Helper()
	c, ok := caseResult(r, id)
	if !ok {
		t.Errorf("no result for case %s", id)
		return c
	}
	if c.State != want {
		t.Errorf("case %s = %s, want %s", id, c.State, want)
	}
	return c
}

func wantFailure(t *testing.T, r Result, caseID, kind string) {
	t.Helper()
	c, ok := caseResult(r, caseID)
	if !ok {
		t.Errorf("no result for case %s, wanted failure kind %q", caseID, kind)
		return
	}
	for _, f := range c.Failures {
		if f.Kind == kind {
			return
		}
	}
	t.Errorf("case %s has no failure of kind %q: %+v", caseID, kind, c.Failures)
}

func wantDimension(t *testing.T, got, want, what string) {
	t.Helper()
	if got != want {
		t.Errorf("dimension %s = %q, want %q", what, got, want)
	}
}
