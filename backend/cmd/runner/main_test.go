package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/runnerapi"
)

// eventsServer mimics `runner serve`: it returns one event for trace "req-1" after a delay, as the
// SDK's asynchronous flush would.
func eventsServer(t *testing.T, delay time.Duration) *httptest.Server {
	t.Helper()
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("trace") == "req-1" && time.Since(start) > delay {
			_, _ = w.Write([]byte(`[{"trace_id":"req-1","event_type":"http_request_failed"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDo_ResponseWithAppEvent(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Request-Id") != "req-1" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers %v", r.Header)
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL"}}`))
	}))
	defer app.Close()
	ev := eventsServer(t, 150*time.Millisecond)

	obs := Do(RequestSpec{BaseURL: app.URL, Method: "POST", Path: "/api/payments", Body: json.RawMessage(`{"installments":0}`),
		RequestID: "req-1", WaitEventMS: 2000, EventsURL: ev.URL}, http.DefaultTransport)
	if obs.Transport != "response" || obs.Status != 500 || !strings.Contains(obs.Body, "INTERNAL") {
		t.Fatalf("obs = %+v", obs)
	}
	if len(obs.AppEvents) != 1 {
		t.Fatalf("app events = %d, want 1 (waited for the async flush)", len(obs.AppEvents))
	}
}

// S09 timing: one docker exec returns the observation and the mock recording read after the
// request, instead of two. A recording that cannot be read is an error, never an empty recording.
func TestRequestWithMocksReturnsBoth(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(201) }))
	defer app.Close()
	in := `{"base_url":"` + app.URL + `","method":"POST","path":"/api/payments","body":{"a":1},"request_id":"req-1"}`
	rec := mockrec.Recording{MockVersion: mockrec.Version, Calls: []mockrec.Call{{Seq: 1, Dependency: "payment_gateway"}}, Counts: map[string]int{"payment_gateway.charge": 1}}

	var out strings.Builder
	if err := requestWithMocks(strings.NewReader(in), &out, http.DefaultTransport, func() (mockrec.Recording, error) { return rec, nil }); err != nil {
		t.Fatal(err)
	}
	var got runnerapi.ObservedRequest
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("output %q: %v", out.String(), err)
	}
	if got.Observation.Status != 201 || got.Recording == nil || len(got.Recording.Calls) != 1 || got.Recording.Counts["payment_gateway.charge"] != 1 {
		t.Fatalf("got %+v", got)
	}

	out.Reset()
	err := requestWithMocks(strings.NewReader(in), &out, http.DefaultTransport, func() (mockrec.Recording, error) { return mockrec.Recording{}, errors.New("control down") })
	if err == nil || out.Len() != 0 {
		t.Fatalf("an unreadable recording must fail the command and print nothing: err=%v out=%q", err, out.String())
	}
}

func TestDo_SuccessDoesNotWaitForEvents(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(201) }))
	defer app.Close()
	start := time.Now()
	obs := Do(RequestSpec{BaseURL: app.URL, Method: "GET", Path: "/", RequestID: "req-1", WaitEventMS: 5000, EventsURL: "http://127.0.0.1:1"}, http.DefaultTransport)
	if obs.Status != 201 || len(obs.AppEvents) != 0 || time.Since(start) > time.Second {
		t.Fatalf("obs = %+v after %v", obs, time.Since(start))
	}
}

func TestDo_ConnectionDroppedIsTransportFailure(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close() // EOF before any response, like a crashed handler without recover middleware
		}
	}))
	defer app.Close()
	obs := Do(RequestSpec{BaseURL: app.URL, Method: "GET", Path: "/"}, http.DefaultTransport)
	if obs.Transport != "transport_failure" || obs.Error == "" {
		t.Fatalf("obs = %+v", obs)
	}
}

func TestDo_SlowResponseIsTimeout(t *testing.T) {
	release := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { <-release }))
	defer func() { close(release); app.Close() }()
	obs := Do(RequestSpec{BaseURL: app.URL, Method: "GET", Path: "/", TimeoutMS: 200}, http.DefaultTransport)
	if obs.Transport != "timeout" {
		t.Fatalf("obs = %+v, want timeout", obs)
	}
}

func TestDo_RawBodyIsSentVerbatim(t *testing.T) {
	var got string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 64)
		n, _ := r.Body.Read(b)
		got = string(b[:n])
		w.WriteHeader(400)
	}))
	defer app.Close()
	raw := `{"amount":`
	obs := Do(RequestSpec{BaseURL: app.URL, Method: "POST", Path: "/", RawBody: &raw}, http.DefaultTransport)
	if obs.Status != 400 || got != raw {
		t.Fatalf("status %d, server got %q", obs.Status, got)
	}
}
