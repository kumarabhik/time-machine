package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Grouping (T01/T02), redaction (I04) and the docket/timeline API (T03), end to end.
func TestDocket_GroupsFailuresIntoIncidents(t *testing.T) {
	ts := newAPI(t)
	post := func(events ...map[string]any) resp {
		r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(events...))
		if r.status != 202 {
			t.Fatalf("ingest = %d %v", r.status, r.body)
		}
		return r
	}
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))

	// Same bug twice (different request ids, times, line numbers, closure numbers) -> one incident.
	post(event("a1", nil), event("a2", func(e map[string]any) {
		e["occurred_at"] = "2026-11-24T11:40:00Z"
		e["trace_id"] = "other-trace"
		frames := e["error"].(map[string]any)["frames"].([]any)
		frames[0].(map[string]any)["line"] = 99
	}))
	// A different bug -> second incident. Staging copy of bug 1 -> third incident (S05).
	post(event("b1", func(e map[string]any) {
		e["error"] = map[string]any{"type": "runtime.Error: invalid memory address or nil pointer dereference",
			"frames": []any{map[string]any{"function": "payment.(*Service).Create.func1", "in_app": true}}}
	}), event("s1", func(e map[string]any) { e["environment"] = "staging" }))
	// Successful requests never create incidents.
	post(event("ok1", func(e map[string]any) {
		e["event_type"] = "http_request_completed"
		delete(e, "error")
		e["response"] = map[string]any{"status": 201}
	}))

	r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
	items, _ := r.body["items"].([]any)
	if r.status != 200 || len(items) != 3 {
		t.Fatalf("docket = %d, %d incidents (want 3): %v", r.status, len(items), r.body)
	}
	var div map[string]any
	for _, it := range items {
		m := it.(map[string]any)
		if m["environment"] == "production" && strings.Contains(m["error_type"].(string), "divide by zero") {
			div = m
		}
	}
	if div == nil || div["occurrence_count"] != 2.0 || div["status"] != "OPEN" {
		t.Fatalf("divide-by-zero incident = %v (want occurrence_count 2)", div)
	}
	if div["first_seen_deployment_id"] != "deploy_102" || div["commit_sha"] != "4f4f358406dea39b48cf50bb4fd7799c871a3ee4" {
		t.Errorf("deployment/commit mapping missing: %v", div)
	}
	if div["first_seen"] != "2026-11-24T11:32:04Z" || div["last_seen"] != "2026-11-24T11:40:00Z" {
		t.Errorf("first/last seen = %v / %v", div["first_seen"], div["last_seen"])
	}

	id := div["id"].(string)
	one := call(t, ts, http.MethodGet, "/api/v1/incidents/"+id, adminToken, nil)
	if one.status != 200 || one.body["id"] != id {
		t.Fatalf("get incident = %d %v", one.status, one.body)
	}
	ev := call(t, ts, http.MethodGet, "/api/v1/incidents/"+id+"/events", adminToken, nil)
	evItems, _ := ev.body["items"].([]any)
	if len(evItems) != 2 {
		t.Fatalf("evidence = %v", ev.body)
	}
	if missing := call(t, ts, http.MethodGet, "/api/v1/incidents/inc_nope", adminToken, nil); missing.status != 404 {
		t.Errorf("unknown incident = %d", missing.status)
	}
	if other := call(t, ts, http.MethodGet, "/api/v1/projects/prj_other/timeline", adminToken, nil); other.status != 404 {
		t.Errorf("other project's timeline = %d, want 404", other.status)
	}
}

func TestDocket_RedactsStoredEvidence(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("r1", func(e map[string]any) {
		e["request"].(map[string]any)["body"] = map[string]any{"customer_id": "cus_p1", "email": "alice@corp.com", "installments": 0}
	})))
	r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
	id := r.body["items"].([]any)[0].(map[string]any)["id"].(string)
	ev := call(t, ts, http.MethodGet, "/api/v1/incidents/"+id+"/events", adminToken, nil)
	body := ev.body["items"].([]any)[0].(map[string]any)["request"].(map[string]any)["body"].(map[string]any)
	if body["email"] == "alice@corp.com" || !strings.HasSuffix(body["email"].(string), "@example.test") {
		t.Errorf("email stored unredacted: %v", body["email"])
	}
	if body["customer_id"] != "cus_p1" || body["installments"] != 0.0 {
		t.Errorf("replay-relevant fields altered: %v", body)
	}
}

func TestTimeline_OrderAndPagination(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("t1", nil)))

	r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/timeline", adminToken, nil)
	items, _ := r.body["items"].([]any)
	if r.status != 200 || len(items) < 3 {
		t.Fatalf("timeline = %d %v", r.status, r.body)
	}
	var prev time.Time
	kinds := map[string]bool{}
	for i, it := range items {
		m := it.(map[string]any)
		ts, _ := time.Parse(time.RFC3339, m["occurred_at"].(string))
		if i > 0 && ts.After(prev) {
			t.Fatalf("timeline not newest-first at %d", i)
		}
		prev = ts
		kinds[m["kind"].(string)] = true
	}
	for _, k := range []string{"deployment", "failure", "incident_opened"} {
		if !kinds[k] {
			t.Errorf("timeline missing kind %q: %v", k, kinds)
		}
	}

	// Page through with limit=1 and make sure we see every item exactly once.
	seen := map[string]bool{}
	cursor := ""
	for range 20 {
		path := "/api/v1/projects/prj_demo/timeline?limit=1"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		p := call(t, ts, http.MethodGet, path, adminToken, nil)
		for _, it := range p.body["items"].([]any) {
			id := it.(map[string]any)["id"].(string)
			if seen[id] {
				t.Fatalf("item %s returned twice", id)
			}
			seen[id] = true
		}
		next, _ := p.body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != len(items) {
		t.Fatalf("paged %d items, full listing had %d", len(seen), len(items))
	}
}

// §33.10 + S04: a recurrence after resolution reopens; a late event from before resolution and an
// event with an untrusted (skewed) timestamp do not.
func TestIncident_ReopenRules(t *testing.T) {
	ts := newAPI(t)
	pool := poolFor(t, ts)
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("o1", nil)))
	if _, err := pool.Exec(context.Background(), `UPDATE incidents SET status = 'RESOLVED', resolved_at = '2026-11-24T12:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	status := func() (string, float64) {
		r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
		m := r.body["items"].([]any)[0].(map[string]any)
		return m["status"].(string), m["reopen_count"].(float64)
	}
	// Late event that happened before resolution: no reopen (S04).
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("o2", func(e map[string]any) { e["occurred_at"] = "2026-11-24T11:50:00Z" })))
	if s, n := status(); s != "RESOLVED" || n != 0 {
		t.Fatalf("after late event: %s/%v, want RESOLVED/0", s, n)
	}
	// Untrusted future timestamp (clock skew): held, no reopen.
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("o3", func(e map[string]any) {
		e["occurred_at"] = now.Add(time.Hour).Format(time.RFC3339)
	})))
	if s, _ := status(); s != "RESOLVED" {
		t.Fatalf("after skewed event: %s, want RESOLVED", s)
	}
	// Trusted recurrence after resolution: reopen.
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("o4", func(e map[string]any) { e["occurred_at"] = "2026-11-24T12:01:00Z" })))
	if s, n := status(); s != "REOPENED" || n != 1 {
		t.Fatalf("after recurrence: %s/%v, want REOPENED/1", s, n)
	}
	// Further events keep it reopened without counting another reopen.
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("o5", func(e map[string]any) { e["occurred_at"] = "2026-11-24T12:02:00Z" })))
	if s, n := status(); s != "REOPENED" || n != 1 {
		t.Fatalf("after another event: %s/%v, want REOPENED/1", s, n)
	}
}
