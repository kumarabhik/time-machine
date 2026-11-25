package api_test

// This file is copied into each historical commit of the demo repo by
// scripts/build_demo_history.py --verify. It proves each bug exists exactly where the
// demo story says it does (design doc §28.5) and nowhere earlier.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

type expectation struct {
	zeroInstallments int // POST /api/payments with installments=0
	unknownCustomer  int // POST /api/payments for a customer that does not exist
	duplicateRefund  int // second full refund of the same payment
}

var expected = map[string]expectation{
	"c0": {zeroInstallments: 422, unknownCustomer: 404, duplicateRefund: 409},
	"c1": {zeroInstallments: 500, unknownCustomer: 404, duplicateRefund: 409},
	"c2": {zeroInstallments: 500, unknownCustomer: 500, duplicateRefund: 409},
	"c3": {zeroInstallments: 500, unknownCustomer: 500, duplicateRefund: 500},
}

type sink struct{ events []tmsdk.Event }

func (s *sink) Enqueue(e tmsdk.Event) bool { s.events = append(s.events, e); return true }

func TestHistory(t *testing.T) {
	commit := os.Getenv("TM_HISTORY_COMMIT")
	want, ok := expected[commit]
	if !ok {
		t.Fatalf("TM_HISTORY_COMMIT=%q is not one of c0..c3", commit)
	}

	st := store.NewMem()
	st.Seed(store.Customer{ID: "cus_p1", Name: "P One", Status: store.CustomerActive},
		store.Account{ID: "acc_p1", CustomerID: "cus_p1", Currency: "USD", Balance: 100_000})
	gw := &gateway.Fake{}
	clock := tmsdk.FixedClock{T: time.Date(2026, 11, 24, 11, 32, 4, 0, time.UTC)}
	idGen := ids.New(42)
	h := &api.Handler{
		Payments: &payment.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
		Refunds:  &refund.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
	}
	events := &sink{}
	srv := httptest.NewServer(tmsdk.Recover(tmsdk.Config{
		Service: "payment-service", Environment: "production", AppModulePrefix: "paymentservice/",
		Sink: events, Clock: clock,
	})(h.Routes()))
	defer srv.Close()

	post := func(path, body string) (int, map[string]any) {
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatalf("POST %s: transport error %v", path, err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}

	if got, _ := post("/api/payments", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}`); got != want.zeroInstallments {
		t.Errorf("%s zero installments: status %d, want %d", commit, got, want.zeroInstallments)
	}
	if got, _ := post("/api/payments", `{"customer_id":"cus_ghost","amount":100,"currency":"USD","installments":1}`); got != want.unknownCustomer {
		t.Errorf("%s unknown customer: status %d, want %d", commit, got, want.unknownCustomer)
	}

	status, pay := post("/api/payments", `{"customer_id":"cus_p1","amount":500,"currency":"USD","installments":1}`)
	if status != http.StatusCreated {
		t.Fatalf("%s valid payment: status %d (valid payments must work at every commit)", commit, status)
	}
	path := "/api/payments/" + pay["payment_id"].(string) + "/refund"
	if got, _ := post(path, `{"amount":500}`); got != http.StatusCreated {
		t.Fatalf("%s first refund: status %d (a first full refund must work at every commit)", commit, got)
	}
	if got, _ := post(path, `{"amount":500}`); got != want.duplicateRefund {
		t.Errorf("%s duplicate refund: status %d, want %d", commit, got, want.duplicateRefund)
	}

	// Every 500 must come from a recovered panic with a usable signature.
	for _, e := range events.events {
		if e.Error == nil || len(e.Error.Frames) == 0 || !e.Error.Frames[0].InApp {
			t.Errorf("%s: failure event without an in-app frame: %+v", commit, e.Error)
			continue
		}
		t.Logf("%s signature: %s at %s (%s:%d)", commit, e.Error.Type, e.Error.Frames[0].Function, e.Error.Frames[0].File, e.Error.Frames[0].Line)
	}
}
