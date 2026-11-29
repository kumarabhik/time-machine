package httpapi_test

// Ingest edge cases from the audit (docs/EDGE_CASE_AUDIT.md): S01 with real concurrency, and
// late or out-of-order events (§32.9).

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

// S01: the same event sent by many producers at the same moment is counted once.
func TestIngest_IdenticalConcurrentEventsAreCountedOnce(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	const senders = 24
	body := batch(event("same-event", nil))
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, duplicates := 0.0, 0.0
	start := make(chan struct{})
	for range senders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, body)
			if r.status != 202 {
				t.Errorf("status %d %v", r.status, r.body)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			accepted += r.body["accepted"].(float64)
			duplicates += r.body["duplicates"].(float64)
		}()
	}
	close(start)
	wg.Wait()
	if accepted != 1 || duplicates != senders-1 {
		t.Fatalf("accepted = %v, duplicates = %v, want 1 and %d", accepted, duplicates, senders-1)
	}
	var events, incidents, count int
	if err := poolFor(t, ts).QueryRow(context.Background(),
		`SELECT (SELECT count(*) FROM events), (SELECT count(*) FROM incidents), COALESCE((SELECT max(occurrence_count) FROM incidents), 0)`).
		Scan(&events, &incidents, &count); err != nil {
		t.Fatal(err)
	}
	if events != 1 || incidents != 1 || count != 1 {
		t.Fatalf("stored events = %d, incidents = %d, occurrence_count = %d, want 1, 1, 1", events, incidents, count)
	}
}

// §32.9: an event that arrives late but happened earlier moves first_seen earlier and never moves
// last_seen back; first_seen never moves later.
func TestIngest_AnOlderEventArrivingLateMovesFirstSeenEarlier(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	at := func(m int) func(map[string]any) {
		return func(e map[string]any) {
			e["occurred_at"] = time.Date(2026, 11, 24, 11, m, 0, 0, time.UTC).Format(time.RFC3339)
		}
	}
	for _, step := range []struct {
		id string
		m  int
	}{{"late-1", 20}, {"late-2", 0}, {"late-3", 10}} {
		if r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event(step.id, at(step.m)))); r.body["accepted"] != 1.0 {
			t.Fatalf("%s: %v", step.id, r.body)
		}
	}
	var first, last time.Time
	var count int
	if err := poolFor(t, ts).QueryRow(context.Background(), `SELECT first_seen, last_seen, occurrence_count FROM incidents`).Scan(&first, &last, &count); err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 24, 11, 0, 0, 0, time.UTC); !first.Equal(want) {
		t.Errorf("first_seen = %s, want %s (the oldest event, although it arrived second)", first, want)
	}
	if want := time.Date(2026, 11, 24, 11, 20, 0, 0, time.UTC); !last.Equal(want) {
		t.Errorf("last_seen = %s, want %s (an older event must not move it back)", last, want)
	}
	if count != 3 {
		t.Errorf("occurrence_count = %d, want 3", count)
	}
}
