package httpapi_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// openStream returns the SSE lines as they arrive.
func openStream(t *testing.T, ts *httptest.Server, id, lastEventID string) (<-chan string, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/investigations/"+id+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	req.Header.Set("Accept", "text/event-stream")
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("stream = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return lines, cancel
}

// readUntil collects lines until one has the prefix, or fails after the timeout.
func readUntil(t *testing.T, lines <-chan string, prefix string) []string {
	t.Helper()
	var got []string
	timeout := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream closed before %q; got %v", prefix, got)
			}
			got = append(got, l)
			if strings.HasPrefix(l, prefix) {
				return got
			}
		case <-timeout:
			t.Fatalf("no %q within 5s; got %v", prefix, got)
		}
	}
}

func queuedInvestigation(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil)))
	items, _ := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil).body["items"].([]any)
	inc := items[0].(map[string]any)["id"].(string)
	return ts, startInvestigation(t, ts, inc, "k1", adminToken, `{"mode":"reproduce_only"}`).body["investigation_id"].(string)
}

// Q05: live events arrive with id and type; the stream ends once the investigation is terminal.
func TestSSE_StreamsLiveEventsAndEnds(t *testing.T) {
	ts, id := queuedInvestigation(t)
	lines, cancel := openStream(t, ts, id, "")
	defer cancel()
	readUntil(t, lines, "retry: ")
	call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil) // writes a status event, terminal
	got := readUntil(t, lines, "event: end")
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "id: 1\nevent: status\ndata: {") || !strings.Contains(joined, `"to":"CANCELLED"`) {
		t.Fatalf("stream:\n%s", joined)
	}
	if !strings.Contains(got[len(got)-1], "event: end") {
		t.Fatalf("last line %q", got[len(got)-1])
	}
}

// Q05: resuming with Last-Event-ID skips what the client already has.
func TestSSE_ResumesFromLastEventID(t *testing.T) {
	ts, id := queuedInvestigation(t)
	call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil)
	lines, cancel := openStream(t, ts, id, "1")
	defer cancel()
	got := readUntil(t, lines, "data: {\"state\"")
	if strings.Contains(strings.Join(got, "\n"), "id: 1\n") {
		t.Fatalf("event 1 replayed after Last-Event-ID 1: %v", got)
	}
}

// Q05: an idle stream sends heartbeats so proxies keep it open.
func TestSSE_Heartbeat(t *testing.T) {
	ts, id := queuedInvestigation(t)
	lines, cancel := openStream(t, ts, id, "")
	defer cancel()
	readUntil(t, lines, ": heartbeat")
}

func TestSSE_UnknownInvestigation(t *testing.T) {
	ts := newAPI(t)
	if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_nope/events", adminToken, nil); r.status != 404 {
		t.Fatalf("status %d", r.status)
	}
}
