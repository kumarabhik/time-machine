package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// crashLoop posts producers x batches x size events concurrently. With hot=true every event has
// the same fingerprint (one incident row, the F-4 worry); otherwise each producer has its own.
func crashLoop(t *testing.T, ts *httptest.Server, producers, batches, size int, hot bool) ([]time.Duration, time.Duration) {
	t.Helper()
	var mu sync.Mutex
	var lat []time.Duration
	var wg sync.WaitGroup
	start := time.Now()
	for p := range producers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range batches {
				evs := make([]map[string]any, size)
				for i := range size {
					evs[i] = event(fmt.Sprintf("p%d-b%d-e%d", p, b, i), func(e map[string]any) {
						e["producer_id"] = fmt.Sprintf("pay-%d/deploy_102", p)
						e["occurred_at"] = time.Date(2026, 11, 24, 11, 0, 0, 0, time.UTC).Add(time.Duration(b*size+i) * time.Second).Format(time.RFC3339)
						if !hot {
							e["error"].(map[string]any)["type"] = fmt.Sprintf("runtime.Error: producer %d failure", p)
						}
					})
				}
				t0 := time.Now()
				r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(evs...))
				d := time.Since(t0)
				if r.status != 202 {
					t.Errorf("batch status %d %v", r.status, r.body)
					return
				}
				mu.Lock()
				lat = append(lat, d)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return lat, time.Since(start)
}

// F-4 correctness under contention: concurrent crash-loop events are all counted, none lost.
func TestIngestCrashLoopCountsEveryEvent(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	crashLoop(t, ts, 4, 5, 10, true)
	var incidents, count int
	if err := poolFor(t, ts).QueryRow(context.Background(), `SELECT count(*), COALESCE(max(occurrence_count), 0) FROM incidents`).Scan(&incidents, &count); err != nil {
		t.Fatal(err)
	}
	if incidents != 1 || count != 200 {
		t.Fatalf("incidents=%d occurrence_count=%d, want 1 and 200", incidents, count)
	}
}

// I09 measurement (review F-4). Opt-in: TM_MEASURE_INGEST=<producers>.
func TestMeasureIngestContention(t *testing.T) {
	producers, _ := strconv.Atoi(os.Getenv("TM_MEASURE_INGEST"))
	if producers <= 0 {
		t.Skip("set TM_MEASURE_INGEST=<producers> to measure")
	}
	const batches, size = 25, 20
	for _, hot := range []bool{true, false} {
		ts := newAPI(t)
		call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
		lat, wall := crashLoop(t, ts, producers, batches, size, hot)
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		n := producers * batches * size
		var count int
		_ = poolFor(t, ts).QueryRow(context.Background(), `SELECT COALESCE(sum(occurrence_count), 0) FROM incidents`).Scan(&count)
		t.Logf("hot=%v producers=%d events=%d wall=%s throughput=%.0f events/s batch p50=%s p95=%s max=%s counted=%d",
			hot, producers, n, wall.Round(time.Millisecond), float64(n)/wall.Seconds(),
			lat[len(lat)/2].Round(time.Millisecond), lat[len(lat)*95/100].Round(time.Millisecond), lat[len(lat)-1].Round(time.Millisecond), count)
		if count != n {
			t.Fatalf("counted %d of %d events", count, n)
		}
	}
}
