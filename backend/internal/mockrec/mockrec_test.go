package mockrec

import (
	"encoding/json"
	"testing"
)

func gateway(ordered bool, fixtures ...Fixture) Plan {
	return Plan{Dependencies: []Dependency{{
		Name:       "payment_gateway",
		Operations: map[string]string{"charge": "POST /v1/charges", "refund": "POST /v1/refunds"},
		Ordered:    ordered,
		Fixtures:   fixtures,
	}}}
}

func ok() Response { return Response{Status: 200, Body: json.RawMessage(`{"ok":true}`)} }

func TestStrictMatchAndRecord(t *testing.T) {
	m, err := New(gateway(true,
		Fixture{Operation: "charge", Match: map[string]any{"amount": 1000}, Times: 1, Required: true, Response: ok()},
	))
	if err != nil {
		t.Fatal(err)
	}
	st, body := m.Handle("payment_gateway", "POST", "/v1/charges", []byte(`{"payment_id":"pay_1","amount":1000}`))
	if st != 200 || string(body) != `{"ok":true}` {
		t.Fatalf("got %d %s", st, body)
	}
	rec := m.Recording()
	if !rec.OK() {
		t.Fatalf("recording not OK: %+v", rec)
	}
	if rec.Counts["payment_gateway.charge"] != 1 || rec.Counts["payment_gateway.refund"] != 0 {
		t.Errorf("counts = %v", rec.Counts)
	}
	c := rec.Calls[0]
	if c.Seq != 1 || c.Operation != "charge" || c.Fixture != 0 || c.Unexpected {
		t.Errorf("call = %+v", c)
	}
}

// §33.12: an unexpected call fails the case.
func TestUnexpectedCalls(t *testing.T) {
	cases := map[string]struct {
		dep, method, path, body string
	}{
		"param mismatch":       {"payment_gateway", "POST", "/v1/charges", `{"amount":999}`},
		"undeclared operation": {"payment_gateway", "DELETE", "/v1/charges", `{}`},
		"unknown dependency":   {"email", "POST", "/send", `{}`},
		"no fixture for op":    {"payment_gateway", "POST", "/v1/refunds", `{"amount":1000}`},
		"not json":             {"payment_gateway", "POST", "/v1/charges", `amount=1000`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, err := New(gateway(false, Fixture{Operation: "charge", Match: map[string]any{"amount": 1000}, Times: 1, Response: ok()}))
			if err != nil {
				t.Fatal(err)
			}
			st, _ := m.Handle(c.dep, c.method, c.path, []byte(c.body))
			if st != UnexpectedStatus {
				t.Errorf("status = %d, want %d", st, UnexpectedStatus)
			}
			rec := m.Recording()
			if rec.OK() || len(rec.Calls) != 1 || !rec.Calls[0].Unexpected || rec.Calls[0].Reason == "" {
				t.Fatalf("recording = %+v", rec)
			}
		})
	}
}

func TestTimesExhaustedIsUnexpected(t *testing.T) {
	m, _ := New(gateway(false, Fixture{Operation: "refund", Times: 1, Response: ok()}))
	m.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{"amount":5}`))
	st, _ := m.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{"amount":5}`))
	if st != UnexpectedStatus {
		t.Fatalf("second refund status = %d", st)
	}
	rec := m.Recording()
	if rec.Counts["payment_gateway.refund"] != 2 || rec.OK() {
		t.Fatalf("both attempts must be counted and the second flagged: %+v", rec)
	}
}

// §33.12: a required fixture left unconsumed fails the case.
func TestUnconsumedRequiredFixture(t *testing.T) {
	m, _ := New(gateway(false,
		Fixture{Operation: "charge", Times: 1, Required: true, Response: ok()},
		Fixture{Operation: "refund", Times: 0, Response: ok()}, // optional, any number
	))
	rec := m.Recording()
	if rec.OK() || len(rec.Unconsumed) != 1 || rec.Unconsumed[0].Operation != "charge" {
		t.Fatalf("recording = %+v", rec)
	}
}

func TestOrderedPlanRejectsOutOfOrder(t *testing.T) {
	m, _ := New(gateway(true,
		Fixture{Operation: "charge", Times: 1, Required: true, Response: ok()},
		Fixture{Operation: "refund", Times: 1, Required: true, Response: ok()},
	))
	if st, _ := m.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{}`)); st != UnexpectedStatus {
		t.Fatalf("refund before charge accepted: %d", st)
	}
	m2, _ := New(gateway(true,
		Fixture{Operation: "charge", Times: 1, Required: true, Response: ok()},
		Fixture{Operation: "refund", Times: 1, Required: true, Response: ok()},
	))
	m2.Handle("payment_gateway", "POST", "/v1/charges", []byte(`{}`))
	m2.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{}`))
	if rec := m2.Recording(); !rec.OK() {
		t.Fatalf("in-order calls rejected: %+v", rec)
	}
}

func TestAnyTimesFixture(t *testing.T) {
	m, _ := New(gateway(false, Fixture{Operation: "charge", Times: 0, Response: ok()}))
	for range 3 {
		if st, _ := m.Handle("payment_gateway", "POST", "/v1/charges", []byte(`{"amount":1}`)); st != 200 {
			t.Fatalf("status %d", st)
		}
	}
	if rec := m.Recording(); !rec.OK() || rec.Counts["payment_gateway.charge"] != 3 {
		t.Fatalf("recording = %+v", rec)
	}
}

func TestMarkSplitsSteps(t *testing.T) {
	m, _ := New(gateway(false, Fixture{Operation: "refund", Times: 0, Response: ok()}))
	m.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{}`))
	mark := m.Mark()
	m.Handle("payment_gateway", "POST", "/v1/refunds", []byte(`{}`))
	since := m.Recording().Since(mark)
	if len(since.Calls) != 1 || since.Counts["payment_gateway.refund"] != 1 {
		t.Fatalf("since = %+v", since)
	}
}

func TestInvalidPlansRejected(t *testing.T) {
	cases := map[string]Plan{
		"fixture for undeclared op": gateway(false, Fixture{Operation: "void", Response: ok()}),
		"bad operation spec":        {Dependencies: []Dependency{{Name: "g", Operations: map[string]string{"x": "nopath"}}}},
		"duplicate dependency": {Dependencies: []Dependency{
			{Name: "g", Operations: map[string]string{"x": "POST /x"}},
			{Name: "g", Operations: map[string]string{"x": "POST /x"}},
		}},
		"bad status":     gateway(false, Fixture{Operation: "charge", Response: Response{Status: 42}}),
		"negative times": gateway(false, Fixture{Operation: "charge", Times: -1, Response: ok()}),
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(p); err == nil {
				t.Fatal("invalid plan accepted")
			}
		})
	}
}

func TestPlanDigestStable(t *testing.T) {
	a := gateway(false, Fixture{Operation: "charge", Match: map[string]any{"amount": 1, "b": "x"}, Response: ok()})
	b := gateway(false, Fixture{Operation: "charge", Match: map[string]any{"b": "x", "amount": 1}, Response: ok()})
	da, err := a.Digest()
	if err != nil {
		t.Fatal(err)
	}
	db, _ := b.Digest()
	if da != db || len(da) != 64 {
		t.Fatalf("digests %s %s", da, db)
	}
}
