package judge

// DEC-036 (what an app-reported failure event looks like to the Judge) and K-DEC-007 (an earlier
// step of a multi-step case that ends in a panic, a transport failure or a timeout makes the
// case ERROR). Written before the code that makes them pass.

import (
	"encoding/json"
	"testing"

	"timemachine/backend/internal/replayengine"
)

// sdkEvent is an IngestEvent as the SDK middleware sends it (contracts openapi IngestEvent).
func sdkEvent(eventType, outcomeClass string) string {
	return `{"event_id":"evt_1","event_type":"` + eventType + `","schema_version":1,"producer_id":"p","service":"payment-service",` +
		`"environment":"development","occurred_at":"2026-11-26T12:00:00Z","response":{"status":500,"outcome_class":"` + outcomeClass + `"}}`
}

func TestDEC036_AppEventsAddOnlyThePanicFailure(t *testing.T) {
	contract := contractFile(t, "payments-create.yaml")
	good := spec{suite: SuiteAdversarial, id: "X1", rule: "valid_payment", method: "POST", path: "/api/payments",
		body: payBody("cus_a", 5000, "USD", 3), status: 201, respBody: payResp(5000, 3),
		apply: applyPayment("cus_a", 5000, 3), calls: map[string]int{"payment_gateway.charge": 1}}
	tests := []struct {
		name  string
		event string
		want  CheckState
	}{
		{"a recovered panic before the response", sdkEvent("http_request_failed", "HTTP_500_RECOVERED"), Fail},
		{"a panic after the response started", sdkEvent("http_request_failed", "PARTIAL_RESPONSE"), Fail},
		{"a failed request without a panic", sdkEvent("http_request_failed", "HTTP_500"), Pass},
		{"a failed request, transport class", sdkEvent("http_request_failed", "TRANSPORT_FAILURE"), Pass},
		{"a panic class on a completed request", sdkEvent("http_request_completed", "HTTP_500_RECOVERED"), Pass},
		{"a business assertion event", sdkEvent("business_assertion_failed", "HTTP_500_RECOVERED"), Pass},
		{"the old placeholder shape is ignored", `{"type":"panic"}`, Pass},
		{"an event with no response", `{"event_type":"http_request_failed"}`, Pass},
		{"an event with no outcome class", `{"event_type":"http_request_failed","response":{"status":500}}`, Pass},
		{"an unknown event type", `{"event_type":"something_new","response":{"outcome_class":"HTTP_500_RECOVERED"}}`, Pass},
		{"not JSON at all", `{{{`, Pass},
		{"a JSON string", `"HTTP_500_RECOVERED"`, Pass},
		{"an empty object", `{}`, Pass},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := good.outcome()
			last(&o).Observation.AppEvents = []json.RawMessage{json.RawMessage(tc.event)}
			re := evalOne(contract, "valid_payment", o)
			if re.state != tc.want {
				t.Errorf("state = %s, want %s (%+v)", re.state, tc.want, re.fails)
			}
			if tc.want == Fail && !hasKind(re, "no_panic") {
				t.Errorf("want a no_panic failure, got %+v", re.fails)
			}
		})
	}
	t.Run("a panic event never rescues missing evidence and never turns MISSING into anything but FAIL or MISSING", func(t *testing.T) {
		o := good.outcome()
		last(&o).DB = nil
		last(&o).Observation.AppEvents = []json.RawMessage{json.RawMessage(sdkEvent("http_request_completed", "HTTP_200"))}
		if re := evalOne(contract, "valid_payment", o); re.state != Missing {
			t.Errorf("state = %s", re.state)
		}
	})
}

// ---- K-DEC-007: earlier steps of a multi-step case ----------------------------------------

func multiWithEarlier(earlier func(*replayengine.StepOutcome)) O {
	o := multiStep(201, refundResp("pay_new", 1000), applyRefundNew("cus_a", "pay_new", 1000), map[string]int{"payment_gateway.refund": 1})
	earlier(&o.Steps[0])
	return o
}

func TestKDEC007_EarlierStepThatPanicsOrFailsToRespondMakesTheCaseError(t *testing.T) {
	refund := contractFile(t, "payments-refund.yaml")
	tests := []struct {
		name    string
		earlier func(*replayengine.StepOutcome)
		want    CheckState
	}{
		{"a recovered panic", func(s *replayengine.StepOutcome) {
			s.Observation.AppEvents = []json.RawMessage{json.RawMessage(sdkEvent("http_request_failed", "HTTP_500_RECOVERED"))}
		}, Errored},
		{"a panic after the response started", func(s *replayengine.StepOutcome) {
			s.Observation.AppEvents = []json.RawMessage{json.RawMessage(sdkEvent("http_request_failed", "PARTIAL_RESPONSE"))}
		}, Errored},
		{"a transport failure", func(s *replayengine.StepOutcome) { s.Observation.Transport = "transport_failure" }, Errored},
		{"a timeout", func(s *replayengine.StepOutcome) { s.Observation.Transport = "timeout" }, Errored},
		// every other status of an earlier step is ignored (user decision, Q-2)
		{"an earlier 400", func(s *replayengine.StepOutcome) { s.Observation.Status = 400 }, Pass},
		{"an earlier 404", func(s *replayengine.StepOutcome) { s.Observation.Status = 404 }, Pass},
		{"an earlier 500 without a panic event", func(s *replayengine.StepOutcome) { s.Observation.Status = 500 }, Pass},
		{"an earlier request that completed normally", func(s *replayengine.StepOutcome) {}, Pass},
		{"an earlier event of another kind", func(s *replayengine.StepOutcome) {
			s.Observation.AppEvents = []json.RawMessage{json.RawMessage(sdkEvent("business_assertion_failed", "HTTP_500_RECOVERED"))}
		}, Pass},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			re := evalOne(refund, "valid_refund", multiWithEarlier(tc.earlier))
			if re.state != tc.want {
				t.Errorf("state = %s, want %s (%+v)", re.state, tc.want, re.fails)
			}
			if tc.want == Errored && !hasKind(re, "precondition") {
				t.Errorf("want a precondition failure, got %+v", re.fails)
			}
		})
	}
	t.Run("the precondition outranks a failure in the last step", func(t *testing.T) {
		o := multiStep(500, `{"error":"panic"}`, nil, nil) // the last step fails
		o.Steps[0].Observation.Transport = "timeout"       // and step 1 never answered
		re := evalOne(refund, "valid_refund", o)
		if re.state != Errored {
			t.Errorf("state = %s, want ERROR: the last step ran on a state that was never established (%+v)", re.state, re.fails)
		}
	})
	t.Run("through Evaluate the case is ERROR, so the verdict is UNPROVEN", func(t *testing.T) {
		r := evaluateWorld(t, refundWorld(t, 422), func(in *Input) {
			patchRuns(in, inCase("P1"), func(o *O) {
				*o = multiWithEarlier(func(s *replayengine.StepOutcome) { s.Observation.Transport = "transport_failure" })
			})
		})
		wantVerdict(t, r, Unproven)
		wantCase(t, r, "P1", Errored)
		wantFailure(t, r, "P1", "precondition")
	})
	t.Run("a single-step case is unaffected", func(t *testing.T) {
		r := evaluateWorld(t, refundWorld(t, 422), nil)
		wantVerdict(t, r, Proven)
	})
}
