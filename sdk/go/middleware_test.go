package tmsdk_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tmsdk "timemachine/sdk"
)

// memSink records events synchronously for assertions.
type memSink struct {
	mu     sync.Mutex
	events []tmsdk.Event
}

func (s *memSink) Enqueue(e tmsdk.Event) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return true
}

func (s *memSink) all() []tmsdk.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tmsdk.Event(nil), s.events...)
}

var frozen = time.Date(2026, 11, 24, 11, 32, 4, 0, time.UTC)

func newConfig(sink tmsdk.Sink) tmsdk.Config {
	return tmsdk.Config{
		Service:         "payment-service",
		Environment:     "production",
		DeploymentID:    "deploy_102",
		ProducerID:      "test-producer",
		AppModulePrefix: "timemachine/sdk_test.",
		Sink:            sink,
		Clock:           tmsdk.FixedClock{T: frozen},
	}
}

//go:noinline
func calculateInstallment(amount, installments int) int {
	return amount / installments
}

// newServer mounts handlers on a real ServeMux behind the middleware and a real HTTP server,
// so the test sees exactly what a client sees.
func newServer(t *testing.T, sink tmsdk.Sink, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	srv := httptest.NewServer(tmsdk.Recover(newConfig(sink))(mux))
	t.Cleanup(srv.Close)
	return srv
}

func TestRecover_PanicBecomesHTTP500NotEOF(t *testing.T) {
	sink := &memSink{}
	srv := newServer(t, sink, map[string]http.HandlerFunc{
		"POST /api/payments": func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Amount, Installments int }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			_ = calculateInstallment(body.Amount, body.Installments)
			w.WriteHeader(http.StatusCreated)
		},
	})

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/payments", strings.NewReader(`{"amount":1000,"installments":0}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret-must-not-be-captured")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client got a transport error instead of HTTP 500: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `"code":"INTERNAL"`) {
		t.Fatalf("body = %s, want JSON error with code INTERNAL", b)
	}

	events := sink.all()
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	e := events[0]
	if e.EventType != tmsdk.EventHTTPRequestFailed || e.SchemaVersion != 1 {
		t.Errorf("event type/version = %s/%d", e.EventType, e.SchemaVersion)
	}
	if e.Response.OutcomeClass != tmsdk.OutcomeHTTP500Recovered || e.Response.Status != 500 {
		t.Errorf("response = %+v", e.Response)
	}
	if e.Error.Type != "runtime.Error: integer divide by zero" {
		t.Errorf("error type = %q", e.Error.Type)
	}
	if !e.OccurredAt.Equal(frozen) {
		t.Errorf("occurred_at = %v, want injected clock %v", e.OccurredAt, frozen)
	}
	if e.Request.RouteTemplate != "/api/payments" {
		t.Errorf("route_template = %q", e.Request.RouteTemplate)
	}
	if _, ok := e.Request.Headers["Authorization"]; ok {
		t.Error("Authorization header was captured")
	}
	if e.Request.Headers["Content-Type"] != "application/json" {
		t.Errorf("headers = %v", e.Request.Headers)
	}
	if string(e.Request.Body) != `{"amount":1000,"installments":0}` {
		t.Errorf("body = %s", e.Request.Body)
	}
	if len(e.Error.Frames) == 0 || !e.Error.Frames[0].InApp || e.Error.Frames[0].Function != "calculateInstallment" {
		t.Errorf("first frame = %+v, want in-app calculateInstallment", e.Error.Frames)
	}
	for _, f := range e.Error.Frames {
		if strings.HasPrefix(f.Function, "runtime.") || strings.HasPrefix(f.Function, "timemachine/sdk.") {
			t.Errorf("runtime/SDK frame leaked: %s", f.Function)
		}
	}
}

func TestRecover_PanicAfterResponseCommittedIsPartial(t *testing.T) {
	sink := &memSink{}
	srv := newServer(t, sink, map[string]http.HandlerFunc{
		"GET /late": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			panic("boom after commit")
		},
	})
	resp, err := http.Get(srv.URL + "/late")
	if err == nil {
		_, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	events := sink.all()
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if got := events[0].Response.OutcomeClass; got != tmsdk.OutcomePartialResponse {
		t.Errorf("outcome = %q, want PARTIAL_RESPONSE", got)
	}
	if events[0].Error.Type != "panic(string)" || events[0].Error.Message != "boom after commit" {
		t.Errorf("error = %+v", events[0].Error)
	}
}

func TestRecover_5xxWithoutPanicIsReported_2xxIsNot(t *testing.T) {
	sink := &memSink{}
	srv := newServer(t, sink, map[string]http.HandlerFunc{
		"GET /fail": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"GET /ok":   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) },
		"GET /bad":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnprocessableEntity) },
	})
	for _, p := range []string{"/ok", "/bad", "/fail"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	events := sink.all()
	if len(events) != 1 {
		t.Fatalf("got %d events, want exactly 1 (for the 502)", len(events))
	}
	if events[0].Response.Status != http.StatusBadGateway || events[0].Error != nil {
		t.Errorf("event = %+v", events[0])
	}
}

func TestRecover_MalformedBodyKeptAsStringAndAppReadsFullBody(t *testing.T) {
	sink := &memSink{}
	var appSaw string
	srv := newServer(t, sink, map[string]http.HandlerFunc{
		"POST /x": func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			appSaw = string(b)
			w.WriteHeader(http.StatusInternalServerError)
		},
	})
	resp, err := http.Post(srv.URL+"/x", "application/json", strings.NewReader(`{"amount":`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if appSaw != `{"amount":` {
		t.Errorf("app read %q", appSaw)
	}
	e := sink.all()[0]
	var s string
	if err := json.Unmarshal(e.Request.Body, &s); err != nil || s != `{"amount":` {
		t.Errorf("captured body = %s (err %v), want JSON string of the raw text", e.Request.Body, err)
	}
}

func TestRecover_OversizedBodyNotCapturedButAppReadsAll(t *testing.T) {
	sink := &memSink{}
	cfg := newConfig(sink)
	cfg.MaxBodyBytes = 16
	big := `{"pad":"` + strings.Repeat("x", 100) + `"}`
	var appLen int
	h := tmsdk.Recover(cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		appLen = len(b)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(big)))
	if appLen != len(big) {
		t.Errorf("app read %d bytes, want %d", appLen, len(big))
	}
	e := sink.all()[0]
	if e.Request.Body != nil || e.CaptureCompleteness["request_body"] != tmsdk.StatusMissing {
		t.Errorf("body = %s, completeness = %v", e.Request.Body, e.CaptureCompleteness)
	}
}

func TestRecover_ErrAbortHandlerIsRepanicked(t *testing.T) {
	sink := &memSink{}
	h := tmsdk.Recover(newConfig(sink))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint
			t.Errorf("recovered %v, want http.ErrAbortHandler", r)
		}
		if len(sink.all()) != 0 {
			t.Error("abort produced a failure event")
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestRecover_TraceIDFromTraceparent(t *testing.T) {
	sink := &memSink{}
	h := tmsdk.Recover(newConfig(sink))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := sink.all()[0].TraceID; got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace id = %q", got)
	}
}

func TestRecover_NilSinkPanicsAtConstruction(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic for missing Sink")
		}
	}()
	tmsdk.Recover(tmsdk.Config{})
}
