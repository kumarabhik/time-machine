// Command runner is the trusted HTTP runner (design doc §33.4, §33.7, roadmap R01).
//
// It runs in its own container on a sandbox's internal network, next to the application under
// test, and is the only thing that talks to the app during a replay:
//
//	runner serve [-listen :9000]             capture the app's SDK telemetry (TM_INGEST_URL points here)
//	             [-mock-listen :9001]        strict dependency mocks: http://runner:9001/<dependency>/...
//	             [-control-listen 127.0.0.1:9002]  loopback only: load the mock plan, read the recording
//	runner wait-ready -url URL [-timeout 30s] poll a readiness endpoint every 200 ms
//	runner request                           read a RequestSpec on stdin, print an Observation on stdout
//	runner request-mock                      the same, then print it with the mock recording (one exec)
//	runner mock-plan                         read a mockrec.Plan on stdin and load it (once per container)
//	runner mock-case                         start a new case on a reused sandbox: read a plan on stdin,
//	                                         drop the old plan and recording (S09, DEC-048)
//	runner mock-mark                         print the current call count
//	runner mock-recording [-since N]         print the mockrec.Recording
//
// The control listener is bound to loopback, so only `docker exec` inside this container can
// load a plan or read the recording; the app on the run network can reach only the mock port.
//
// The outcome class (status, transport failure, timeout) is measured here, never reported by the
// app. App-reported events are attached separately and labelled as such.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/runnerapi"
)

// RequestSpec and Observation are shared with the replay engine.
type (
	RequestSpec = runnerapi.RequestSpec
	Observation = runnerapi.Observation
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: runner serve|wait-ready|request")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "wait-ready":
		err = waitReady(os.Args[2:])
	case "request":
		err = request(os.Stdin, os.Stdout)
	case "request-mock":
		err = requestWithMocks(os.Stdin, os.Stdout, http.DefaultTransport, localRecording)
	case "mock-plan":
		err = control(http.MethodPut, "/mock/plan", os.Stdin, os.Stdout)
	case "mock-case":
		err = control(http.MethodPut, "/mock/case", os.Stdin, os.Stdout)
	case "mock-mark":
		err = control(http.MethodGet, "/mock/mark", nil, os.Stdout)
	case "mock-recording":
		err = mockRecording(os.Args[2:], os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "runner:", err)
		os.Exit(1)
	}
}

// ---------- serve: capture SDK telemetry ----------

type store struct {
	mu      sync.Mutex
	byTrace map[string][]json.RawMessage
	all     []json.RawMessage
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", ":9000", "listen address")
	mockListen := fs.String("mock-listen", ":9001", "strict mock listen address")
	controlListen := fs.String("control-listen", controlAddr, "loopback control address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mocks := &mockHolder{}
	errc := make(chan error, 3)
	go func() { errc <- listenAndServe(*mockListen, mocks.serveMock()) }()
	go func() { errc <- listenAndServe(*controlListen, mocks.serveControl()) }()
	st := &store{byTrace: map[string][]json.RawMessage{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest/events", func(w http.ResponseWriter, r *http.Request) {
		var batch struct {
			Events []json.RawMessage `json:"events"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&batch); err != nil {
			http.Error(w, "bad batch", http.StatusBadRequest)
			return
		}
		st.mu.Lock()
		for _, e := range batch.Events {
			var meta struct {
				TraceID string `json:"trace_id"`
			}
			_ = json.Unmarshal(e, &meta)
			st.byTrace[meta.TraceID] = append(st.byTrace[meta.TraceID], e)
			st.all = append(st.all, e)
		}
		st.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"accepted":` + fmt.Sprint(len(batch.Events)) + `,"duplicates":0,"rejected":[]}`))
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		var out []json.RawMessage
		if trace := r.URL.Query().Get("trace"); trace != "" {
			out = append(out, st.byTrace[trace]...)
		} else {
			out = append(out, st.all...)
		}
		st.mu.Unlock()
		if out == nil {
			out = []json.RawMessage{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	go func() { errc <- listenAndServe(*listen, mux) }()
	return <-errc
}

func listenAndServe(addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}

// ---------- wait-ready ----------

func waitReady(args []string) error {
	fs := flag.NewFlagSet("wait-ready", flag.ContinueOnError)
	url := fs.String("url", "", "readiness URL")
	timeout := fs.Duration("timeout", 30*time.Second, "give up after")
	if err := fs.Parse(args); err != nil {
		return err
	}
	deadline := time.Now().Add(*timeout)
	client := &http.Client{Timeout: time.Second}
	for {
		resp, err := client.Get(*url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err == nil {
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
			return fmt.Errorf("not ready after %s: %w", *timeout, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ---------- request ----------

func request(in io.Reader, out io.Writer) error {
	var spec RequestSpec
	if err := json.NewDecoder(in).Decode(&spec); err != nil {
		return fmt.Errorf("read spec: %w", err)
	}
	obs := Do(spec, http.DefaultTransport)
	return json.NewEncoder(out).Encode(obs)
}

// requestWithMocks sends the request, then reads the mock recording, and prints both. A
// recording that cannot be read fails the command: it is never reported as empty.
func requestWithMocks(in io.Reader, out io.Writer, transport http.RoundTripper, recording func() (mockrec.Recording, error)) error {
	var spec RequestSpec
	if err := json.NewDecoder(in).Decode(&spec); err != nil {
		return fmt.Errorf("read spec: %w", err)
	}
	obs := Do(spec, transport)
	rec, err := recording()
	if err != nil {
		return fmt.Errorf("mock recording: %w", err)
	}
	return json.NewEncoder(out).Encode(runnerapi.ObservedRequest{Observation: obs, Recording: &rec})
}

// localRecording reads the recording through the loopback control listener.
func localRecording() (mockrec.Recording, error) {
	var buf bytes.Buffer
	if err := control(http.MethodGet, "/mock/recording", nil, &buf); err != nil {
		return mockrec.Recording{}, err
	}
	var rec mockrec.Recording
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		return mockrec.Recording{}, err
	}
	return rec, nil
}

// Do sends the request and classifies what happened. Exported for tests.
func Do(spec RequestSpec, transport http.RoundTripper) Observation {
	if spec.TimeoutMS <= 0 {
		spec.TimeoutMS = 10000
	}
	if spec.EventsURL == "" {
		spec.EventsURL = "http://127.0.0.1:9000"
	}
	obs := Observation{RequestID: spec.RequestID}

	var body io.Reader
	switch {
	case spec.RawBody != nil:
		body = strings.NewReader(*spec.RawBody)
	case len(spec.Body) > 0:
		body = bytes.NewReader(spec.Body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(spec.TimeoutMS)*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, spec.Method, strings.TrimRight(spec.BaseURL, "/")+spec.Path, body)
	if err != nil {
		obs.Transport, obs.Error = "transport_failure", err.Error()
		return obs
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
	if spec.RequestID != "" {
		req.Header.Set("X-Request-Id", spec.RequestID) // the SDK uses it as trace_id
	}

	start := time.Now()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err == nil {
		var b []byte
		b, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err == nil {
			obs.Transport, obs.Status, obs.Body = "response", resp.StatusCode, string(b)
			obs.Headers = map[string]string{"Content-Type": resp.Header.Get("Content-Type")}
		}
	}
	obs.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		obs.Error = err.Error()
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
			obs.Transport = "timeout"
		} else {
			obs.Transport = "transport_failure"
		}
	}

	if spec.WaitEventMS > 0 && spec.RequestID != "" && (obs.Transport != "response" || obs.Status >= 500) {
		obs.AppEvents = waitEvents(spec.EventsURL, spec.RequestID, time.Duration(spec.WaitEventMS)*time.Millisecond)
	}
	return obs
}

// waitEvents polls the local capture for the app's events about this request. The SDK flushes
// asynchronously (default every second), so a short wait is expected.
func waitEvents(base, trace string, wait time.Duration) []json.RawMessage {
	deadline := time.Now().Add(wait)
	client := &http.Client{Timeout: time.Second}
	for {
		resp, err := client.Get(base + "/events?trace=" + trace)
		if err == nil {
			var evs []json.RawMessage
			_ = json.NewDecoder(resp.Body).Decode(&evs)
			resp.Body.Close()
			if len(evs) > 0 {
				return evs
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}
