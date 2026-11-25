package tmsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tmsdk "timemachine/sdk"
)

// recSender records batch sizes. If gate is non-nil, Send blocks until the gate is closed.
type recSender struct {
	mu      sync.Mutex
	batches []int
	total   int
	gate    chan struct{}
	err     error
}

func (s *recSender) Send(ctx context.Context, events []tmsdk.Event) error {
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, len(events))
	s.total += len(events)
	return s.err
}

func (s *recSender) snapshot() ([]int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.batches...), s.total
}

func ev(i int) tmsdk.Event { return tmsdk.Event{EventID: "e" + string(rune('a'+i%26))} }

func TestCollector_BackpressureDropsInsteadOfBlocking(t *testing.T) {
	sender := &recSender{gate: make(chan struct{})} // flusher stuck on the first batch
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BufferSize: 4, BatchSize: 1, FlushInterval: time.Hour, SendTimeout: time.Minute})

	start := time.Now()
	accepted := 0
	for i := range 100 {
		if c.Enqueue(ev(i)) {
			accepted++
		}
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("Enqueue blocked for %v under backpressure", elapsed)
	}
	st := c.Stats()
	if st.Dropped == 0 || st.Dropped+st.Enqueued != 100 {
		t.Fatalf("stats = %+v, want drops counted and enqueued+dropped = 100", st)
	}
	// Buffer 4 + at most 1 batch taken by the stuck flusher.
	if accepted > 5 {
		t.Fatalf("accepted %d events with a buffer of 4", accepted)
	}
	close(sender.gate)
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, total := sender.snapshot(); total != accepted {
		t.Errorf("sent %d, want every accepted event (%d) delivered on close", total, accepted)
	}
}

func TestCollector_BatchesAndFlushesOnClose(t *testing.T) {
	sender := &recSender{}
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BufferSize: 100, BatchSize: 3, FlushInterval: time.Hour})
	for i := range 7 {
		if !c.Enqueue(ev(i)) {
			t.Fatal("unexpected drop")
		}
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	batches, total := sender.snapshot()
	if total != 7 {
		t.Fatalf("sent %d events, want 7 (batches %v)", total, batches)
	}
	for _, b := range batches {
		if b > 3 {
			t.Errorf("batch of %d exceeds BatchSize 3", b)
		}
	}
	if st := c.Stats(); st.Sent != 7 || st.Dropped != 0 || st.Failed != 0 {
		t.Errorf("stats = %+v", st)
	}
}

func TestCollector_FlushIntervalSendsPartialBatch(t *testing.T) {
	sender := &recSender{}
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BatchSize: 100, FlushInterval: 20 * time.Millisecond})
	defer func() { _ = c.Close(context.Background()) }()
	c.Enqueue(ev(1))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, total := sender.snapshot(); total == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("partial batch was not flushed by the interval")
}

func TestCollector_EnqueueAfterCloseIsDroppedAndDoubleCloseErrors(t *testing.T) {
	c := tmsdk.NewCollector(&recSender{}, tmsdk.CollectorConfig{})
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.Enqueue(ev(1)) {
		t.Error("Enqueue succeeded after Close")
	}
	if c.Stats().Dropped != 1 {
		t.Errorf("dropped = %d, want 1", c.Stats().Dropped)
	}
	if err := c.Close(context.Background()); !errors.Is(err, tmsdk.ErrCollectorClosed) {
		t.Errorf("second Close err = %v", err)
	}
}

// After MaxAttempts the batch is given up and counted, never silently lost.
func TestCollector_PersistentSendErrorsAreRetriedThenCountedAsFailed(t *testing.T) {
	sender := &recSender{err: errors.New("ingest down")}
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BatchSize: 2, MaxAttempts: 3, RetryBackoff: time.Millisecond})
	for i := range 4 {
		c.Enqueue(ev(i))
	}
	_ = c.Close(context.Background())
	st := c.Stats()
	if st.Failed != 4 || st.Sent != 0 {
		t.Errorf("stats = %+v, want 4 failed", st)
	}
	if st.Retried != 4 { // 2 batches x 2 retries each
		t.Errorf("retried = %d, want 4", st.Retried)
	}
	if batches, _ := sender.snapshot(); len(batches) != 6 { // 2 batches x 3 attempts
		t.Errorf("send attempts = %d, want 6", len(batches))
	}
}

// F-3: an ingest outage shorter than the retry budget loses nothing, and every retry carries the
// SAME event IDs, so the server-side dedupe (S01) prevents double counting.
type flakySender struct {
	mu       sync.Mutex
	failures int
	seen     [][]string
}

func (f *flakySender) Send(_ context.Context, events []tmsdk.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.EventID
	}
	f.seen = append(f.seen, ids)
	if f.failures > 0 {
		f.failures--
		return errors.New("connection refused")
	}
	return nil
}

func TestCollector_TransientOutageIsRetriedWithSameEventIDs(t *testing.T) {
	sender := &flakySender{failures: 2}
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BatchSize: 10, RetryBackoff: time.Millisecond})
	for i := range 3 {
		c.Enqueue(tmsdk.Event{EventID: "evt_" + string(rune('a'+i))})
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := c.Stats()
	if st.Sent != 3 || st.Failed != 0 || st.Retried != 2 {
		t.Fatalf("stats = %+v, want 3 sent, 0 failed, 2 retries", st)
	}
	if len(sender.seen) != 3 {
		t.Fatalf("attempts = %d, want 3", len(sender.seen))
	}
	for _, attempt := range sender.seen[1:] {
		if strings.Join(attempt, ",") != strings.Join(sender.seen[0], ",") {
			t.Fatalf("retry changed event IDs: %v vs %v", attempt, sender.seen[0])
		}
	}
}

func TestCollector_ConcurrentEnqueueAndClose(t *testing.T) {
	sender := &recSender{}
	c := tmsdk.NewCollector(sender, tmsdk.CollectorConfig{BufferSize: 64, BatchSize: 8, FlushInterval: time.Millisecond})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				c.Enqueue(ev(g*1000 + i))
			}
		}()
	}
	time.Sleep(2 * time.Millisecond)
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	st := c.Stats()
	if st.Enqueued+st.Dropped != 1600 {
		t.Errorf("enqueued %d + dropped %d != 1600", st.Enqueued, st.Dropped)
	}
	if _, total := sender.snapshot(); uint64(total) != st.Enqueued {
		t.Errorf("sent %d, enqueued %d: accepted events were lost", total, st.Enqueued)
	}
}

func TestHTTPSender_PostsBatchWithBearerToken(t *testing.T) {
	var gotAuth string
	var gotBody struct {
		Events []tmsdk.Event `json:"events"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	s := &tmsdk.HTTPSender{URL: srv.URL, Token: "tok"}
	if err := s.Send(context.Background(), []tmsdk.Event{ev(1), ev(2)}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok" || len(gotBody.Events) != 2 {
		t.Errorf("auth = %q, events = %d", gotAuth, len(gotBody.Events))
	}
}

func TestHTTPSender_Non2xxIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	err := (&tmsdk.HTTPSender{URL: srv.URL}).Send(context.Background(), []tmsdk.Event{ev(1)})
	if err == nil {
		t.Fatal("expected error for HTTP 413")
	}
}
