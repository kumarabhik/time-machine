package replayengine

import (
	"encoding/json"
	"testing"

	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

const sha = "f7f87e9402521c19d7f340bf946f9e32b740cef5"

func panicEvent(trace string, status int, class string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"event_id": "evt_1", "trace_id": trace, "event_type": "request.failed",
		"response": map[string]any{"status": status, "outcome_class": class},
		"error": map[string]any{
			"type": "runtime.Error: integer divide by zero",
			"frames": []map[string]any{
				{"function": "net/http.HandlerFunc.ServeHTTP", "file": "net/http/server.go", "line": 2220, "in_app": false},
				{"function": "payment.CalculateInstallment", "file": "payment/installment.go", "line": 12, "in_app": true},
				{"function": "payment.(*Service).Create.func1", "file": "payment/service.go", "line": 40, "in_app": true},
			},
		},
	})
	return b
}

var running = sandbox.ContainerState{Running: true}

func TestObservedSignature(t *testing.T) {
	tests := []struct {
		name      string
		obs       runnerapi.Observation
		state     sandbox.ContainerState
		wantClass string
		wantType  string
		wantLoc   replay.Location
		wantNFr   int
	}{
		{
			name:      "recovered panic with stack",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 500, AppEvents: []json.RawMessage{panicEvent("r1", 500, "HTTP_500_RECOVERED")}},
			state:     running,
			wantClass: replay.OutcomeHTTP500Recovered,
			wantType:  "runtime.Error: integer divide by zero",
			wantLoc:   replay.Location{File: "payment/installment.go", Line: 12},
			wantNFr:   2,
		},
		{
			name:      "plain 422 has no stack",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 422},
			state:     running,
			wantClass: "HTTP_422",
		},
		{
			name:      "app claims recovery but runner saw 200: the runner wins",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 200, AppEvents: []json.RawMessage{panicEvent("r1", 500, "HTTP_500_RECOVERED")}},
			state:     running,
			wantClass: "HTTP_200",
			wantType:  "runtime.Error: integer divide by zero",
			wantLoc:   replay.Location{File: "payment/installment.go", Line: 12},
			wantNFr:   2,
		},
		{
			name:      "event for another request is ignored",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 500, AppEvents: []json.RawMessage{panicEvent("other", 500, "HTTP_500_RECOVERED")}},
			state:     running,
			wantClass: "HTTP_500",
		},
		{
			name:      "malformed event is ignored",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 500, AppEvents: []json.RawMessage{json.RawMessage(`{"error":`)}},
			state:     running,
			wantClass: "HTTP_500",
		},
		{
			name:      "connection dropped, process gone",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "transport_failure"},
			state:     sandbox.ContainerState{Running: false, ExitCode: 2},
			wantClass: replay.OutcomeProcessCrash,
		},
		{
			name:      "connection dropped, process OOM-killed",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "transport_failure"},
			state:     sandbox.ContainerState{OOMKilled: true},
			wantClass: replay.OutcomeResourceKilled,
		},
		{
			name:      "connection dropped, process alive",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "transport_failure"},
			state:     running,
			wantClass: replay.OutcomeTransportFailure,
		},
		{
			name:      "timeout",
			obs:       runnerapi.Observation{RequestID: "r1", Transport: "timeout"},
			state:     running,
			wantClass: replay.OutcomeTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sig := ObservedSignature(sha, "POST /api/payments", tt.obs, tt.state)
			if sig.OutcomeClass != tt.wantClass || sig.ErrorType != tt.wantType || sig.Location != tt.wantLoc || len(sig.AppFrames) != tt.wantNFr {
				t.Fatalf("got %+v", sig)
			}
			if sig.CommitSHA != sha || sig.Operation != "POST /api/payments" {
				t.Fatalf("identity fields: %+v", sig)
			}
		})
	}
}

func TestObservedSignatureFramesAreInAppOnlyInnermostFirst(t *testing.T) {
	obs := runnerapi.Observation{RequestID: "r1", Transport: "response", Status: 500, AppEvents: []json.RawMessage{panicEvent("r1", 500, "HTTP_500_RECOVERED")}}
	sig := ObservedSignature(sha, "op", obs, running)
	want := []string{"payment.CalculateInstallment", "payment.(*Service).Create.func1"}
	if len(sig.AppFrames) != 2 || sig.AppFrames[0] != want[0] || sig.AppFrames[1] != want[1] {
		t.Fatalf("frames %v", sig.AppFrames)
	}
}
