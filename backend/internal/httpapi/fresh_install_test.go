package httpapi_test

import (
	"context"
	"net/http"
	"testing"
)

// R07 (review F-7): two fresh installs that ingest the same evidence assign the same IDs to
// events, incidents and deployments, so recorded agent responses and fixtures keyed by them
// replay on any machine.
func TestFreshInstallsAgreeOnIDs(t *testing.T) {
	ids := func() map[string]string {
		ts := newAPI(t)
		call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
		if r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil), event("a2", func(e map[string]any) {
			e["occurred_at"] = "2026-11-24T11:40:00Z"
		}))); r.status != 202 {
			t.Fatalf("ingest = %d %v", r.status, r.body)
		}
		out := map[string]string{}
		pool := poolFor(t, ts)
		for name, q := range map[string]string{
			"events":      `SELECT string_agg(id, ',' ORDER BY source_event_id) FROM events`,
			"incidents":   `SELECT string_agg(id, ',' ORDER BY id) FROM incidents`,
			"deployments": `SELECT string_agg(id, ',' ORDER BY id) FROM deployments`,
			"links":       `SELECT string_agg(incident_id || '/' || event_id, ',' ORDER BY event_id) FROM incident_events`,
		} {
			var v *string
			if err := pool.QueryRow(context.Background(), q).Scan(&v); err != nil || v == nil {
				t.Fatalf("%s: %v %v", name, v, err)
			}
			out[name] = *v
		}
		return out
	}
	a, b := ids(), ids()
	for k := range a {
		if a[k] != b[k] {
			t.Errorf("%s differ between fresh installs:\n  %s\n  %s", k, a[k], b[k])
		}
	}
	t.Logf("ids: %v", a)
}
