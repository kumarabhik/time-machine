package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func startInvestigation(t *testing.T, ts *httptest.Server, incident, key, token, body string) resp {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/incidents/"+incident+"/investigations", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return resp{status: r.StatusCode, body: m}
}

// T04 + M05 through the real API: 202, idempotent replay, 409 with the existing ID, 404s, auth.
func TestStartInvestigation_OneActivePerIncident(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	if r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil))); r.status != 202 {
		t.Fatalf("ingest = %d %v", r.status, r.body)
	}
	r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
	items, _ := r.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("incidents = %v", r.body)
	}
	inc := items[0].(map[string]any)["id"].(string)

	body := `{"mode":"reproduce_and_repair","max_patch_attempts":3}`
	first := startInvestigation(t, ts, inc, "k1", adminToken, body)
	if first.status != http.StatusAccepted || first.body["status"] != "QUEUED" || first.body["incident_id"] != inc {
		t.Fatalf("start = %d %v", first.status, first.body)
	}
	id := first.body["investigation_id"].(string)
	if first.body["status_url"] != "/api/v1/investigations/"+id || first.body["events_url"] != "/api/v1/investigations/"+id+"/events" {
		t.Errorf("urls = %v", first.body)
	}

	if again := startInvestigation(t, ts, inc, "k1", adminToken, body); again.status != http.StatusAccepted || again.body["investigation_id"] != id {
		t.Fatalf("idempotent replay = %d %v", again.status, again.body)
	}
	if changed := startInvestigation(t, ts, inc, "k1", adminToken, `{"mode":"reproduce_only"}`); changed.status != http.StatusConflict || changed.code() != "IDEMPOTENCY_KEY_REUSED" {
		t.Fatalf("changed body = %d %v", changed.status, changed.body)
	}
	dup := startInvestigation(t, ts, inc, "k2", adminToken, body)
	if dup.status != http.StatusConflict || dup.code() != "ACTIVE_INVESTIGATION_EXISTS" || dup.body["existing_investigation_id"] != id {
		t.Fatalf("second active = %d %v", dup.status, dup.body)
	}

	var pinned, snapshot string
	if err := poolFor(t, ts).QueryRow(t.Context(), `SELECT pinned_occurrence_id, evidence_snapshot_ref FROM investigations WHERE id = $1`, id).Scan(&pinned, &snapshot); err != nil {
		t.Fatal(err)
	}
	if pinned == "" || snapshot == "" {
		t.Errorf("pinned=%q snapshot=%q", pinned, snapshot)
	}
}

func TestStartInvestigation_Rejections(t *testing.T) {
	ts := newAPI(t)
	body := `{"mode":"reproduce_and_repair"}`
	cases := []struct {
		name, incident, key, token, body string
		status                           int
		code                             string
	}{
		{"unknown incident", "inc_nope", "k", adminToken, body, 404, "NOT_FOUND"},
		{"ingest token", "inc_nope", "k", ingestToken, body, 401, ""},
		{"no token", "inc_nope", "k", "", body, 401, ""},
		{"missing idempotency key", "inc_nope", "", adminToken, body, 400, ""},
		{"bad mode", "inc_nope", "k", adminToken, `{"mode":"yolo"}`, 422, "VALIDATION_FAILED"},
		{"too many attempts", "inc_nope", "k", adminToken, `{"mode":"reproduce_only","max_patch_attempts":9}`, 422, "VALIDATION_FAILED"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := startInvestigation(t, ts, c.incident, c.key, c.token, c.body)
			if r.status != c.status || (c.code != "" && r.code() != c.code) {
				t.Fatalf("got %d %v, want %d %s", r.status, r.body, c.status, c.code)
			}
		})
	}
}
