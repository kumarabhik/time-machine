// Package tmsdk is the Time Machine Go SDK: a recover middleware that turns panics into
// HTTP 500 plus a failure event, and a bounded asynchronous collector that ships events to the
// ingest API without ever blocking production requests (design doc §6.1, §32.2, FR38).
//
// Event shapes mirror contracts/openapi.yaml#/components/schemas/IngestEvent.
package tmsdk

import (
	"encoding/json"
	"time"
)

// SchemaVersion is the ingest event schema version this SDK emits.
const SchemaVersion = 1

// Event types accepted by the ingest API.
const (
	EventHTTPRequestFailed       = "http_request_failed"
	EventHTTPRequestCompleted    = "http_request_completed"
	EventBusinessAssertionFailed = "business_assertion_failed"
)

// Outcome classes the SDK can observe from inside the app. The trusted runner records its own
// outcome classes during replay; these are evidence only (§33.4, §33.7).
const (
	OutcomeHTTP500Recovered = "HTTP_500_RECOVERED"
	OutcomePartialResponse  = "PARTIAL_RESPONSE"
)

// Input capture status values (§33.11).
const (
	StatusCaptured = "CAPTURED"
	StatusRedacted = "REDACTED"
	StatusMissing  = "MISSING"
)

// Event is one telemetry event sent to POST /api/v1/ingest/events.
type Event struct {
	EventID             string            `json:"event_id"`
	ProducerID          string            `json:"producer_id"`
	EventType           string            `json:"event_type"`
	SchemaVersion       int               `json:"schema_version"`
	Service             string            `json:"service"`
	Environment         string            `json:"environment"`
	DeploymentID        string            `json:"deployment_id,omitempty"`
	TraceID             string            `json:"trace_id,omitempty"`
	OccurredAt          time.Time         `json:"occurred_at"`
	Request             *Request          `json:"request,omitempty"`
	Response            *Response         `json:"response,omitempty"`
	Error               *ErrorInfo        `json:"error,omitempty"`
	PreStateRef         string            `json:"pre_state_ref,omitempty"`
	CaptureCompleteness map[string]string `json:"capture_completeness,omitempty"`
}

// Request is the captured, allowlisted and redacted HTTP request.
type Request struct {
	Method        string            `json:"method"`
	Path          string            `json:"path"`
	RouteTemplate string            `json:"route_template,omitempty"`
	Query         map[string]string `json:"query,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	AuthRole      string            `json:"auth_role,omitempty"`
	// Body is the parsed JSON body when the body is valid JSON, the raw text as a JSON string
	// when it is not (so malformed-JSON failures stay replayable), or nil when not captured.
	Body json.RawMessage `json:"body,omitempty"`
}

// Response is what the app observed about its own response.
type Response struct {
	Status       int    `json:"status,omitempty"`
	OutcomeClass string `json:"outcome_class,omitempty"`
}

// ErrorInfo describes a recovered panic or an error response.
type ErrorInfo struct {
	Type    string  `json:"type"`
	Message string  `json:"message,omitempty"`
	Frames  []Frame `json:"frames,omitempty"`
}

// Frame is one stack frame. Function names have the application module prefix stripped,
// e.g. "payment.CalculateInstallment" or "payment.(*Service).Create".
type Frame struct {
	Function string `json:"function"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	InApp    bool   `json:"in_app"`
}
