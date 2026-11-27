// Package runnerapi is the wire format between the replay engine and the trusted runner
// (cmd/runner). Both sides import it so the formats cannot drift.
package runnerapi

import (
	"encoding/json"

	"timemachine/backend/internal/mockrec"
)

// RequestSpec is one HTTP request to send.
type RequestSpec struct {
	BaseURL     string            `json:"base_url"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        json.RawMessage   `json:"body,omitempty"`
	RawBody     *string           `json:"raw_body,omitempty"`
	TimeoutMS   int               `json:"timeout_ms"`
	RequestID   string            `json:"request_id"`
	WaitEventMS int               `json:"wait_event_ms"` // how long to wait for the app's failure event
	EventsURL   string            `json:"events_url"`    // local capture endpoint, default http://127.0.0.1:9000
}

// Observation is what the trusted runner saw.
type Observation struct {
	RequestID string `json:"request_id"`
	// Transport is "response", "transport_failure" or "timeout" (measured, not reported).
	Transport string            `json:"transport"`
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      string            `json:"body,omitempty"`
	Error     string            `json:"error,omitempty"`
	LatencyMS int64             `json:"latency_ms"`
	// AppEvents are failure events the app emitted for this request. App-reported: usable as
	// baseline evidence (DEC-018), never as verification of a candidate patch (§33.7).
	AppEvents []json.RawMessage `json:"app_events,omitempty"`
}

// ObservedRequest is the output of `runner request-mock`: the observation and the strict mock's
// recording read right after the request, in one call (S09 timing).
type ObservedRequest struct {
	Observation Observation        `json:"observation"`
	Recording   *mockrec.Recording `json:"recording"`
}
