package replayengine

import (
	"encoding/json"
	"errors"
	"testing"

	"timemachine/backend/internal/runnerapi"
)

func TestScenarioValidate(t *testing.T) {
	ok := Scenario{Steps: []Step{{ID: "pay"}, {ID: "refund1"}, {ID: "refund2"}}}
	if f, err := ok.validate(); err != nil || f != 2 {
		t.Fatalf("default failing step = %d, %v; want 2 (last)", f, err)
	}
	ok.FailingStep = "refund1"
	if f, _ := ok.validate(); f != 1 {
		t.Fatalf("failing step = %d, want 1", f)
	}
	bad := map[string]Scenario{
		"no steps":         {},
		"too many steps":   {Steps: []Step{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}, {ID: "f"}}},
		"duplicate id":     {Steps: []Step{{ID: "a"}, {ID: "a"}}},
		"empty id":         {Steps: []Step{{ID: ""}}},
		"unknown failing":  {Steps: []Step{{ID: "a"}}, FailingStep: "zzz"},
		"bad var name":     {Steps: []Step{{ID: "a", Save: map[string]string{"1x": "/id"}}}},
		"not a pointer":    {Steps: []Step{{ID: "a", Save: map[string]string{"x": "id"}}}},
		"var name with \"": {Steps: []Step{{ID: "a", Save: map[string]string{`a"b`: "/id"}}}},
	}
	for name, sc := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := sc.validate(); !errors.Is(err, ErrScenario) {
				t.Fatalf("err = %v, want ErrScenario", err)
			}
		})
	}
}

func TestResolveEscapes(t *testing.T) {
	req := runnerapi.RequestSpec{
		Path:    "/api/payments/${pid}/refund",
		Headers: map[string]string{"Idempotency-Key": "k-${pid}"},
		Body:    json.RawMessage(`{"note":"${pid}","amount":5}`),
	}
	got, err := resolve(req, map[string]string{"pid": "pay_1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "/api/payments/pay_1/refund" || got.Headers["Idempotency-Key"] != "k-pay_1" || string(got.Body) != `{"note":"pay_1","amount":5}` {
		t.Fatalf("resolved = %+v body %s", got, got.Body)
	}
	if req.Headers["Idempotency-Key"] != "k-${pid}" {
		t.Fatal("resolve modified the input headers")
	}

	// A hostile saved value can't add path segments or break out of a JSON string.
	evil := `../admin"},"amount":999,"x":{"y":"`
	got, err = resolve(req, map[string]string{"pid": evil})
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "/api/payments/..%2Fadmin%22%7D%2C%22amount%22:999%2C%22x%22:%7B%22y%22:%22/refund" {
		t.Errorf("path = %q", got.Path)
	}
	var body map[string]any
	if err := json.Unmarshal(got.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["amount"] != 5.0 || body["note"] != evil {
		t.Errorf("body injection: %s", got.Body)
	}
	got, _ = resolve(req, map[string]string{"pid": "a\r\nX-Evil: 1"})
	if got.Headers["Idempotency-Key"] != "k-aX-Evil: 1" {
		t.Errorf("header = %q, control characters must be stripped", got.Headers["Idempotency-Key"])
	}
}

func TestResolveUnknownVariableFails(t *testing.T) {
	_, err := resolve(runnerapi.RequestSpec{Path: "/p/${nope}"}, map[string]string{})
	if err == nil {
		t.Fatal("unknown variable resolved")
	}
}

func TestSave(t *testing.T) {
	obs := runnerapi.Observation{Transport: "response", Body: `{"payment_id":"pay_9","n":12345678901234567890,"items":[{"id":"i0"}],"a/b":"slash","t~x":"tilde","obj":{}}`}
	got, err := save(obs, map[string]string{"pid": "/payment_id", "n": "/n", "first": "/items/0/id", "s": "/a~1b", "t": "/t~0x"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"pid": "pay_9", "n": "12345678901234567890", "first": "i0", "s": "slash", "t": "tilde"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	for name, c := range map[string]struct {
		obs runnerapi.Observation
		ptr string
	}{
		"missing member": {obs, "/nope"},
		"object value":   {obs, "/obj"},
		"bad index":      {obs, "/items/5/id"},
		"not json":       {runnerapi.Observation{Transport: "response", Body: "oops"}, "/x"},
		"no response":    {runnerapi.Observation{Transport: "timeout"}, "/x"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := save(c.obs, map[string]string{"v": c.ptr}); err == nil {
				t.Fatal("save succeeded")
			}
		})
	}
}
