package tmsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Sink accepts events. Enqueue must never block the caller.
type Sink interface {
	Enqueue(Event) bool
}

// Sender delivers a batch of events. Implementations may block; the collector calls them from
// its own goroutine only. The slice is reused after Send returns, so Send must not retain it.
type Sender interface {
	Send(ctx context.Context, events []Event) error
}

// HTTPSender posts batches to the ingest API: POST {URL} with a bearer ingest token.
type HTTPSender struct {
	URL    string // e.g. http://timemachine:8080/api/v1/ingest/events
	Token  string
	Client *http.Client
}

// Send posts one batch. Any non-2xx response is an error.
func (s *HTTPSender) Send(ctx context.Context, events []Event) error {
	body, err := json.Marshal(struct {
		Events []Event `json:"events"`
	}{Events: events})
	if err != nil {
		return fmt.Errorf("marshal batch: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.Token)
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("post batch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("ingest returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// CollectorConfig bounds memory and latency. Zero values get safe defaults.
type CollectorConfig struct {
	BufferSize    int           // max queued events; extra events are dropped and counted (default 1024)
	BatchSize     int           // max events per Send (default 100)
	FlushInterval time.Duration // max time an event waits in a partial batch (default 1s)
	SendTimeout   time.Duration // per-Send deadline (default 5s)
	// MaxAttempts bounds delivery tries per batch (default 4 = 1 + 3 retries). Retries resend the
	// same event IDs, which the ingest API de-duplicates, so delivery is at-least-once without
	// double counting (review F-3).
	MaxAttempts int
	// RetryBackoff is the first retry delay; it doubles per retry up to 2s, with ±50% jitter
	// (default 200ms).
	RetryBackoff time.Duration
	// sleep is replaced in tests.
	sleep func(time.Duration)
}

func (c CollectorConfig) withDefaults() CollectorConfig {
	if c.BufferSize <= 0 {
		c.BufferSize = 1024
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 100
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = time.Second
	}
	if c.SendTimeout <= 0 {
		c.SendTimeout = 5 * time.Second
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 4
	}
	if c.RetryBackoff <= 0 {
		c.RetryBackoff = 200 * time.Millisecond
	}
	if c.sleep == nil {
		c.sleep = time.Sleep
	}
	return c
}

// Stats are cumulative counters. Dropped events are tracked, never hidden (§6.1).
type Stats struct {
	Enqueued uint64
	Sent     uint64
	Dropped  uint64
	Failed   uint64 // events given up on after MaxAttempts
	Retried  uint64 // batch retries performed
}

// Collector buffers events in a bounded queue and ships them in batches from one goroutine.
// Under backpressure it drops events instead of blocking production requests.
type Collector struct {
	cfg    CollectorConfig
	sender Sender
	queue  chan Event

	mu     sync.RWMutex // guards closed against concurrent Enqueue
	closed bool

	stop chan struct{}
	done chan struct{}

	enqueued, sent, dropped, failed, retried atomic.Uint64
}

// ErrCollectorClosed is returned by Close when called twice.
var ErrCollectorClosed = errors.New("tmsdk: collector already closed")

// NewCollector starts the background flusher.
func NewCollector(sender Sender, cfg CollectorConfig) *Collector {
	cfg = cfg.withDefaults()
	c := &Collector{
		cfg:    cfg,
		sender: sender,
		queue:  make(chan Event, cfg.BufferSize),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go c.run()
	return c
}

// Enqueue adds an event without blocking. It returns false if the event was dropped because
// the buffer is full or the collector is closed.
func (c *Collector) Enqueue(e Event) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		c.dropped.Add(1)
		return false
	}
	select {
	case c.queue <- e:
		c.enqueued.Add(1)
		return true
	default:
		c.dropped.Add(1)
		return false
	}
}

// Stats returns a snapshot of the counters.
func (c *Collector) Stats() Stats {
	return Stats{
		Enqueued: c.enqueued.Load(),
		Sent:     c.sent.Load(),
		Dropped:  c.dropped.Load(),
		Failed:   c.failed.Load(),
		Retried:  c.retried.Load(),
	}
}

// Close stops accepting events, flushes everything already queued and waits for the flusher,
// or returns ctx.Err() if ctx expires first.
func (c *Collector) Close(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrCollectorClosed
	}
	c.closed = true
	c.mu.Unlock()
	close(c.stop)
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("tmsdk: close: %w", ctx.Err())
	}
}

func (c *Collector) run() {
	defer close(c.done)
	ticker := time.NewTicker(c.cfg.FlushInterval)
	defer ticker.Stop()
	batch := make([]Event, 0, c.cfg.BatchSize)

	for {
		select {
		case e := <-c.queue:
			batch = append(batch, e)
			if len(batch) >= c.cfg.BatchSize {
				batch = c.flush(batch)
			}
		case <-ticker.C:
			batch = c.flush(batch)
		case <-c.stop:
			// No Enqueue can succeed after closed=true, so draining until empty is complete.
			for {
				select {
				case e := <-c.queue:
					batch = append(batch, e)
					if len(batch) >= c.cfg.BatchSize {
						batch = c.flush(batch)
					}
				default:
					c.flush(batch)
					return
				}
			}
		}
	}
}

// jitter spreads retries to between 50% and 150% of d, so many producers recovering from the
// same ingest outage do not retry in lockstep.
func jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(rand.Int64N(int64(d)+1))
}

// flush sends the batch, retrying failed sends with backoff, and returns an empty slice ready
// for reuse.
func (c *Collector) flush(batch []Event) []Event {
	if len(batch) == 0 {
		return batch
	}
	delay := c.cfg.RetryBackoff
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), c.cfg.SendTimeout)
		err := c.sender.Send(ctx, batch)
		cancel()
		if err == nil {
			c.sent.Add(uint64(len(batch)))
			return batch[:0]
		}
		if attempt >= c.cfg.MaxAttempts {
			c.failed.Add(uint64(len(batch)))
			return batch[:0]
		}
		c.retried.Add(1)
		c.cfg.sleep(jitter(delay))
		delay = min(delay*2, 2*time.Second)
	}
}
