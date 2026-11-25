package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	tmsdk "timemachine/sdk"

	"paymentservice/api"
	"paymentservice/gateway"
	"paymentservice/ids"
	"paymentservice/payment"
	"paymentservice/refund"
	"paymentservice/store"
)

// These tests check the service against every rule in contracts/business/payments-create.yaml
// and payments-refund.yaml, through the real HTTP stack with the SDK middleware in front.

type env struct {
	t     *testing.T
	srv   *httptest.Server
	store *store.Mem
	gw    *gateway.Fake
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st := store.NewMem()
	st.Seed(store.Customer{ID: "cus_p1", Name: "P One", Status: store.CustomerActive},
		store.Account{ID: "acc_p1", CustomerID: "cus_p1", Currency: "USD", Balance: 100_000})
	st.Seed(store.Customer{ID: "cus_p2", Name: "P Two", Status: store.CustomerActive},
		store.Account{ID: "acc_p2", CustomerID: "cus_p2", Currency: "USD", Balance: 200})
	st.Seed(store.Customer{ID: "cus_eur", Name: "Euro", Status: store.CustomerActive},
		store.Account{ID: "acc_eur", CustomerID: "cus_eur", Currency: "EUR", Balance: 5_000})
	st.Seed(store.Customer{ID: "cus_closed", Name: "Closed", Status: store.CustomerClosed},
		store.Account{ID: "acc_closed", CustomerID: "cus_closed", Currency: "USD", Balance: 5_000})
	st.Seed(store.Customer{ID: "cus_noacct", Name: "No Account", Status: store.CustomerActive}, store.Account{})

	gw := &gateway.Fake{}
	clock := tmsdk.FixedClock{T: time.Date(2026, 11, 24, 11, 32, 4, 0, time.UTC)}
	idGen := ids.New(42)
	h := &api.Handler{
		Payments: &payment.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
		Refunds:  &refund.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
	}
	wrapped := tmsdk.Recover(tmsdk.Config{
		Service: "payment-service", Environment: "development", AppModulePrefix: "paymentservice/",
		Sink: noopSink{}, Clock: clock,
	})(h.Routes())
	srv := httptest.NewServer(wrapped)
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, store: st, gw: gw}
}

type noopSink struct{}

func (noopSink) Enqueue(tmsdk.Event) bool { return true }

type reply struct {
	status int
	body   map[string]any
}

func (r reply) errorCode() string {
	e, _ := r.body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func (e *env) post(path, body string) reply {
	e.t.Helper()
	resp, err := http.Post(e.srv.URL+path, "application/json", bytes.NewBufferString(body))
	if err != nil {
		e.t.Fatalf("POST %s: transport error %v (a panic must never surface as EOF)", path, err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return reply{status: resp.StatusCode, body: m}
}

type state struct {
	accounts map[string]store.Account
	payments map[string]store.Payment
	refunds  []store.Refund
	ledger   []store.LedgerEntry
	charges  int
	refundsG int
}

func (e *env) snap() state {
	a, p, r, l := e.store.Snapshot()
	return state{accounts: a, payments: p, refunds: r, ledger: l, charges: e.gw.Count("charge"), refundsG: e.gw.Count("refund")}
}

// assertInvariants checks the contract invariants that must hold after every case.
func (e *env) assertInvariants() {
	e.t.Helper()
	s := e.snap()
	sums := map[string]int64{}
	for _, l := range s.ledger {
		sums[l.RefType+":"+l.RefID] += l.Amount
	}
	for ref, sum := range sums {
		if sum != 0 {
			e.t.Errorf("invariant ledger_balanced: %s sums to %d", ref, sum)
		}
	}
	for id, a := range s.accounts {
		if a.Balance < 0 {
			e.t.Errorf("invariant no_negative_balance: %s = %d", id, a.Balance)
		}
	}
	refunded := map[string]int64{}
	for _, r := range s.refunds {
		refunded[r.PaymentID] += r.Amount
	}
	for id, p := range s.payments {
		if p.FirstInstallmentAmount+p.InstallmentAmount*(p.Installments-1) != p.Amount {
			e.t.Errorf("invariant installment_plan_sums_to_amount: %s", id)
		}
		if refunded[id] > p.Amount {
			e.t.Errorf("invariant refunds_not_exceeding_payment: %s refunded %d of %d", id, refunded[id], p.Amount)
		}
	}
}

func (e *env) assertNothingChanged(before state) {
	e.t.Helper()
	after := e.snap()
	for id, a := range before.accounts {
		if after.accounts[id].Balance != a.Balance {
			e.t.Errorf("accounts changed: %s %d -> %d", id, a.Balance, after.accounts[id].Balance)
		}
	}
	if len(after.payments) != len(before.payments) || len(after.refunds) != len(before.refunds) || len(after.ledger) != len(before.ledger) {
		e.t.Errorf("rows inserted: payments %d->%d refunds %d->%d ledger %d->%d",
			len(before.payments), len(after.payments), len(before.refunds), len(after.refunds), len(before.ledger), len(after.ledger))
	}
	if after.charges != before.charges || after.refundsG != before.refundsG {
		e.t.Errorf("gateway called: charges %d->%d refunds %d->%d", before.charges, after.charges, before.refundsG, after.refundsG)
	}
}

func TestCreatePayment_InvalidInputRules(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		allowed []int
		code    string
	}{
		{"malformed_json", `{"amount":`, []int{400}, "MALFORMED_JSON"},
		{"empty object", `{}`, []int{400, 422}, "INVALID_CUSTOMER_ID"},
		{"json array", `[1,2]`, []int{400, 422}, "INVALID_CUSTOMER_ID"},
		{"bad customer id", `{"customer_id":"bob","amount":100,"currency":"USD","installments":1}`, []int{400, 422}, "INVALID_CUSTOMER_ID"},
		{"amount zero (T05)", `{"customer_id":"cus_p1","amount":0,"currency":"USD","installments":1}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"amount negative (T06)", `{"customer_id":"cus_p1","amount":-5,"currency":"USD","installments":1}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"amount above max (T04)", `{"customer_id":"cus_p1","amount":9223372036854775807,"currency":"USD","installments":1}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"amount as string", `{"customer_id":"cus_p1","amount":"100","currency":"USD","installments":1}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"amount fraction", `{"customer_id":"cus_p1","amount":10.5,"currency":"USD","installments":1}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"invalid currency (T19)", `{"customer_id":"cus_p1","amount":100,"currency":"GBP","installments":1}`, []int{400, 422}, "INVALID_CURRENCY"},
		{"installments zero (T01)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments negative (T02)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":-1}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments min int (T03)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":-9223372036854775808}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments missing (T09)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD"}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments null (T10)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":null}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments string (T11)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":"0"}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments fraction (T12)", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":1.5}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"installments above 24", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":25}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"empty idempotency key", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2,"idempotency_key":""}`, []int{400, 422}, "INVALID_IDEMPOTENCY_KEY"},
		{"installments exceed amount (T07)", `{"customer_id":"cus_p1","amount":5,"currency":"USD","installments":12}`, []int{400, 422}, "INVALID_INSTALLMENTS"},
		{"unknown customer (T16)", `{"customer_id":"cus_ghost","amount":100,"currency":"USD","installments":1}`, []int{404}, "CUSTOMER_NOT_FOUND"},
		{"customer without account", `{"customer_id":"cus_noacct","amount":100,"currency":"USD","installments":1}`, []int{404, 422}, "ACCOUNT_NOT_FOUND"},
		{"closed customer", `{"customer_id":"cus_closed","amount":100,"currency":"USD","installments":1}`, []int{403, 422}, "CUSTOMER_CLOSED"},
		{"currency mismatch", `{"customer_id":"cus_eur","amount":100,"currency":"USD","installments":1}`, []int{422}, "CURRENCY_MISMATCH"},
		{"insufficient funds (T18)", `{"customer_id":"cus_p2","amount":201,"currency":"USD","installments":1}`, []int{402, 422}, "INSUFFICIENT_FUNDS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			before := e.snap()
			r := e.post("/api/payments", tc.body)
			if !slices.Contains(tc.allowed, r.status) {
				t.Errorf("status %d not in allowed %v (body %v)", r.status, tc.allowed, r.body)
			}
			if r.errorCode() != tc.code {
				t.Errorf("error code %q, want %q", r.errorCode(), tc.code)
			}
			e.assertNothingChanged(before)
			e.assertInvariants()
		})
	}
}

func TestCreatePayment_ValidDebitsExactlyAndChargesOnce(t *testing.T) {
	e := newEnv(t)
	r := e.post("/api/payments", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":3}`)
	if r.status != http.StatusCreated {
		t.Fatalf("status %d, body %v", r.status, r.body)
	}
	for _, f := range []string{"payment_id", "amount", "currency", "installments", "installment_amount", "first_installment_amount", "status"} {
		if _, ok := r.body[f]; !ok {
			t.Errorf("response missing field %s", f)
		}
	}
	// T08: 1000 / 3 -> 333, 333 and a first installment of 334.
	if r.body["installment_amount"] != 333.0 || r.body["first_installment_amount"] != 334.0 {
		t.Errorf("plan = %v / %v, want 333 / 334", r.body["installment_amount"], r.body["first_installment_amount"])
	}
	s := e.snap()
	if s.accounts["acc_p1"].Balance != 99_000 {
		t.Errorf("payer balance %d, want 99000", s.accounts["acc_p1"].Balance)
	}
	if s.accounts["acc_p2"].Balance != 200 || s.accounts["acc_eur"].Balance != 5_000 {
		t.Error("another customer's balance changed")
	}
	if len(s.payments) != 1 || len(s.ledger) != 2 || s.charges != 1 || s.refundsG != 0 {
		t.Errorf("payments %d ledger %d charges %d refunds %d", len(s.payments), len(s.ledger), s.charges, s.refundsG)
	}
	for _, p := range s.payments {
		if p.CustomerID != "cus_p1" || p.Currency != "USD" || p.Amount != 1000 || p.Installments != 3 || p.Status != "CAPTURED" {
			t.Errorf("payment row = %+v", p)
		}
	}
	e.assertInvariants()
}

func TestCreatePayment_IntegralFloatIsAnInteger(t *testing.T) {
	e := newEnv(t)
	r := e.post("/api/payments", `{"customer_id":"cus_p1","amount":1000.0,"currency":"USD","installments":2.0}`)
	if r.status != http.StatusCreated {
		t.Fatalf("status %d: JSON Schema treats 1000.0 as an integer, so the app must too", r.status)
	}
}

func TestCreatePayment_IdempotencyReplayAndConflict(t *testing.T) {
	e := newEnv(t)
	body := `{"customer_id":"cus_p1","amount":500,"currency":"USD","installments":1,"idempotency_key":"k1"}`
	first := e.post("/api/payments", body)
	if first.status != http.StatusCreated {
		t.Fatalf("first status %d", first.status)
	}
	before := e.snap()
	second := e.post("/api/payments", body) // T20
	if second.status != http.StatusOK || second.body["payment_id"] != first.body["payment_id"] {
		t.Errorf("replay = %d %v, want 200 with the same payment_id", second.status, second.body["payment_id"])
	}
	e.assertNothingChanged(before)

	conflict := e.post("/api/payments", `{"customer_id":"cus_p1","amount":600,"currency":"USD","installments":1,"idempotency_key":"k1"}`) // T21
	if conflict.status != http.StatusConflict || conflict.errorCode() != "IDEMPOTENCY_CONFLICT" {
		t.Errorf("conflict = %d %s", conflict.status, conflict.errorCode())
	}
	e.assertNothingChanged(before)
	if e.gw.Count("charge") != 1 {
		t.Errorf("charged %d times, want at most once", e.gw.Count("charge"))
	}
	e.assertInvariants()
}

func TestCreatePayment_GatewayFailureRollsBack(t *testing.T) {
	e := newEnv(t)
	e.gw.Err = errors.New("gateway down")
	before := e.snap()
	r := e.post("/api/payments", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	if r.status != http.StatusBadGateway || r.errorCode() != "GATEWAY_ERROR" {
		t.Errorf("got %d %s", r.status, r.errorCode())
	}
	e.assertNothingChanged(before)
}

func (e *env) pay(amount int) string {
	e.t.Helper()
	r := e.post("/api/payments", `{"customer_id":"cus_p1","amount":`+itoa(amount)+`,"currency":"USD","installments":1}`)
	if r.status != http.StatusCreated {
		e.t.Fatalf("setup payment failed: %d %v", r.status, r.body)
	}
	return r.body["payment_id"].(string)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestRefund_Rules(t *testing.T) {
	cases := []struct {
		name    string
		path    func(pid string) string
		body    string
		allowed []int
		code    string
	}{
		{"malformed_json", func(pid string) string { return "/api/payments/" + pid + "/refund" }, `{`, []int{400}, "MALFORMED_JSON"},
		{"payment_not_found", func(string) string { return "/api/payments/pay_missing/refund" }, `{"amount":1}`, []int{404}, "PAYMENT_NOT_FOUND"},
		{"invalid_amount zero", func(pid string) string { return "/api/payments/" + pid + "/refund" }, `{"amount":0}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"invalid_amount string", func(pid string) string { return "/api/payments/" + pid + "/refund" }, `{"amount":"5"}`, []int{400, 422}, "INVALID_AMOUNT"},
		{"refund exceeds payment (T22)", func(pid string) string { return "/api/payments/" + pid + "/refund" }, `{"amount":1001}`, []int{409, 422}, "REFUND_EXCEEDS_PAYMENT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			pid := e.pay(1000)
			before := e.snap()
			r := e.post(tc.path(pid), tc.body)
			if !slices.Contains(tc.allowed, r.status) || r.errorCode() != tc.code {
				t.Errorf("got %d %q, want one of %v with %q", r.status, r.errorCode(), tc.allowed, tc.code)
			}
			e.assertNothingChanged(before)
			e.assertInvariants()
		})
	}
}

func TestRefund_PartialThenExceedThenFullThenAlreadyRefunded(t *testing.T) {
	e := newEnv(t)
	pid := e.pay(1000)
	path := "/api/payments/" + pid + "/refund"

	r := e.post(path, `{"amount":400}`)
	if r.status != http.StatusCreated || r.body["refunded_total"] != 400.0 {
		t.Fatalf("partial refund = %d %v", r.status, r.body)
	}
	if bal := e.snap().accounts["acc_p1"].Balance; bal != 100_000-1000+400 {
		t.Errorf("balance after partial refund = %d", bal)
	}

	before := e.snap()
	if r := e.post(path, `{"amount":700}`); r.errorCode() != "REFUND_EXCEEDS_PAYMENT" {
		t.Errorf("over-refund = %d %s", r.status, r.errorCode())
	}
	e.assertNothingChanged(before)

	if r := e.post(path, `{"amount":600}`); r.status != http.StatusCreated || r.body["refunded_total"] != 1000.0 {
		t.Fatalf("final refund = %d %v", r.status, r.body)
	}

	before = e.snap()
	if r := e.post(path, `{"amount":1}`); r.status != http.StatusConflict || r.errorCode() != "ALREADY_REFUNDED" {
		t.Errorf("refund after full refund = %d %s", r.status, r.errorCode())
	}
	e.assertNothingChanged(before)
	e.assertInvariants()
}

// The duplicate-refund scenario from design doc §33.11 (T23): the second full refund must be 409
// and must not credit the customer again.
func TestRefund_DuplicateRefundScenario(t *testing.T) {
	e := newEnv(t)
	pid := e.pay(500)
	path := "/api/payments/" + pid + "/refund"
	if r := e.post(path, `{"amount":500}`); r.status != http.StatusCreated {
		t.Fatalf("first refund = %d %v", r.status, r.body)
	}
	before := e.snap()
	r := e.post(path, `{"amount":500}`)
	if r.status != http.StatusConflict || r.errorCode() != "ALREADY_REFUNDED" {
		t.Errorf("duplicate refund = %d %s, want 409 ALREADY_REFUNDED", r.status, r.errorCode())
	}
	e.assertNothingChanged(before)
	if bal := e.snap().accounts["acc_p1"].Balance; bal != 100_000 {
		t.Errorf("balance %d, want 100000 (credited exactly once)", bal)
	}
	e.assertInvariants()
}

func TestHealthz(t *testing.T) {
	e := newEnv(t)
	resp, err := http.Get(e.srv.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	resp.Body.Close()
}
