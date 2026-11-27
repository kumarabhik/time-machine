package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"timemachine/backend/internal/mockrec"
)

// controlAddr is loopback only: the app container cannot reach it.
const controlAddr = "127.0.0.1:9002"

// mockHolder serves the strict mock. Until a plan is loaded every call is unexpected (fail
// closed). PUT /mock/plan loads a plan only once per container; on a sandbox reused across cases
// (S09) PUT /mock/case starts each case with a new plan and an empty recording.
type mockHolder struct {
	mu       sync.Mutex
	mock     *mockrec.Mock
	preCalls []mockrec.Call // calls that arrived before any plan
}

func (h *mockHolder) serveMock() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dep, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		m := h.mock
		if m == nil {
			h.preCalls = append(h.preCalls, mockrec.Call{
				Seq: len(h.preCalls) + 1, Dependency: dep, Method: r.Method, Path: "/" + rest,
				Fixture: -1, Status: mockrec.UnexpectedStatus, Unexpected: true, Reason: "no mock plan loaded",
			})
		}
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if m == nil {
			w.WriteHeader(mockrec.UnexpectedStatus)
			_, _ = w.Write([]byte(`{"error":"strict mock: no plan loaded"}`))
			return
		}
		status, resp := m.Handle(dep, r.Method, "/"+rest, body)
		w.WriteHeader(status)
		_, _ = w.Write(resp)
	})
}

func (h *mockHolder) serveControl() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /mock/plan", func(w http.ResponseWriter, r *http.Request) {
		var plan mockrec.Plan
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&plan); err != nil {
			http.Error(w, "bad plan: "+err.Error(), http.StatusBadRequest)
			return
		}
		m, err := mockrec.New(plan)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.mock != nil {
			http.Error(w, "plan already loaded", http.StatusConflict)
			return
		}
		h.mock = m
		_, _ = w.Write([]byte(`{"loaded":true}`))
	})
	// A new case on a reused sandbox (S09, DEC-048): the old plan and every recorded call are
	// discarded first, so nothing of the previous case can count for this one. A refused plan
	// leaves no plan, and every call is unexpected until a valid one arrives (fail closed).
	mux.HandleFunc("PUT /mock/case", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.mock, h.preCalls = nil, nil
		var plan mockrec.Plan
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&plan); err != nil {
			http.Error(w, "bad plan: "+err.Error(), http.StatusBadRequest)
			return
		}
		m, err := mockrec.New(plan)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.mock = m
		_, _ = w.Write([]byte(`{"loaded":true}`))
	})
	mux.HandleFunc("GET /mock/mark", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, len(h.recording().Calls))
	})
	mux.HandleFunc("GET /mock/recording", func(w http.ResponseWriter, r *http.Request) {
		rec := h.recording()
		if s := r.URL.Query().Get("since"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				http.Error(w, "bad since", http.StatusBadRequest)
				return
			}
			rec = rec.Since(n)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rec)
	})
	return mux
}

// recording merges calls made before the plan (all unexpected) with the mock's own record.
func (h *mockHolder) recording() mockrec.Recording {
	h.mu.Lock()
	m, pre := h.mock, append([]mockrec.Call{}, h.preCalls...)
	h.mu.Unlock()
	rec := mockrec.Recording{MockVersion: mockrec.Version, Counts: map[string]int{}, Unconsumed: []mockrec.Unconsumed{}}
	if m != nil {
		rec = m.Recording()
	}
	for i := range rec.Calls {
		rec.Calls[i].Seq += len(pre)
	}
	rec.Calls = append(pre, rec.Calls...)
	return rec
}

// control calls the loopback control listener; it runs inside the container via docker exec.
func control(method, path string, body io.Reader, out io.Writer) error {
	req, err := http.NewRequest(method, "http://"+controlAddr+path, body)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("control %s: %w", path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("control %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	_, err = out.Write(b)
	return err
}

func mockRecording(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("mock-recording", flag.ContinueOnError)
	since := fs.Int("since", 0, "only calls after this mark")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return control(http.MethodGet, "/mock/recording?since="+strconv.Itoa(*since), nil, out)
}
