package experiment

import (
	"encoding/json"
	"errors"
	"testing"

	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
)

func TestApplyMergePatch(t *testing.T) {
	req := runnerapi.RequestSpec{Method: "POST", Path: "/api/payments", Headers: map[string]string{"A": "1"},
		Body: json.RawMessage(`{"amount":1000,"installments":0,"meta":{"x":1,"y":2}}`)}
	o, err := ParseOverride(json.RawMessage(`{"body":{"installments":2,"meta":{"y":null}},"headers":{"B":"2"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Apply(req, o)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.Unmarshal(got.Body, &body)
	if body["installments"] != 2.0 || body["amount"] != 1000.0 || len(body["meta"].(map[string]any)) != 1 {
		t.Fatalf("body %s", got.Body)
	}
	if got.Headers["A"] != "1" || got.Headers["B"] != "2" || req.Headers["B"] != "" {
		t.Fatalf("headers %v (original %v)", got.Headers, req.Headers)
	}
	if string(req.Body) != `{"amount":1000,"installments":0,"meta":{"x":1,"y":2}}` {
		t.Fatal("original request modified")
	}
}

func TestParseOverrideRejects(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown field":   `{"body":{},"method":"DELETE"}`,
		"relative path":   `{"path":"api/x"}`,
		"changes nothing": `{}`,
		"not json":        `{`,
	} {
		if _, err := ParseOverride(json.RawMessage(raw)); !errors.Is(err, ErrOverride) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestEvaluate(t *testing.T) {
	expected := replay.Signature{CommitSHA: "c", Operation: "POST /api/payments", OutcomeClass: replay.OutcomeHTTP500Recovered,
		ErrorType: "runtime.Error: integer divide by zero", AppFrames: []string{"payment.CalculateInstallment"},
		Location: replay.Location{File: "payment/installment.go", Line: 12}}
	other := expected
	other.ErrorType, other.Location.Line = "runtime.Error: nil pointer dereference", 40
	cases := []struct {
		name     string
		observed replay.Signature
		incomp   string
		want     bool
	}{
		{"failure gone, 201", replay.Signature{CommitSHA: "c", Operation: "POST /api/payments", OutcomeClass: "HTTP_201"}, "", true},
		{"failure gone, dependency 502", replay.Signature{CommitSHA: "c", Operation: "POST /api/payments", OutcomeClass: "HTTP_502"}, "", true},
		{"same failure", expected, "", false},
		{"another panic", other, "", false},
		{"crash", replay.Signature{OutcomeClass: replay.OutcomeProcessCrash}, "", false},
		{"timeout", replay.Signature{OutcomeClass: replay.OutcomeTimeout}, "", false},
		{"nothing observed", replay.Signature{}, "", false},
		{"incomplete", replay.Signature{OutcomeClass: "HTTP_201"}, "save failed", false},
	}
	for _, c := range cases {
		if r := Evaluate(expected, c.observed, c.incomp); r.Supported != c.want || r.Reason == "" {
			t.Errorf("%s: %+v, want supported=%v", c.name, r, c.want)
		}
	}
}
