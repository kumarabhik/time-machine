package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// M06 through the API: GET shows the state; context resumes a waiting investigation once.
func TestInvestigation_GetAndSubmitContext(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil)))
	items, _ := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil).body["items"].([]any)
	inc := items[0].(map[string]any)["id"].(string)
	id := startInvestigation(t, ts, inc, "k1", adminToken, `{"mode":"reproduce_only"}`).body["investigation_id"].(string)

	g := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id, adminToken, nil)
	dims, _ := g.body["dimensions"].(map[string]any)
	if g.status != 200 || g.body["state"] != "QUEUED" || dims["replay_fidelity"] != "FORENSIC" || dims["candidate_verdict"] != "NOT_EVALUATED" {
		t.Fatalf("get = %d %v", g.status, g.body)
	}
	if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_nope", adminToken, nil); r.status != 404 {
		t.Fatalf("unknown = %d", r.status)
	}

	ctxBody := []byte(`{"inputs":[{"name":"auth_context","value":{"role":"customer"}}]}`)
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/context", adminToken, ctxBody); r.status != 409 || r.code() != "NOT_WAITING_FOR_CONTEXT" {
		t.Fatalf("context while queued = %d %v", r.status, r.body)
	}

	pool := poolFor(t, ts)
	if _, err := pool.Exec(t.Context(), `UPDATE investigations SET status = 'WAITING_FOR_CONTEXT' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_h', $1, 1, '{}', 'sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'APPROXIMATE', '{"auth_context":{"status":"MISSING"}}')`, id); err != nil {
		t.Fatal(err)
	}
	r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/context", adminToken, ctxBody)
	if r.status != 202 || r.body["state"] != "BUILDING_MANIFEST" {
		t.Fatalf("context = %d %v", r.status, r.body)
	}
	if again := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/context", adminToken, ctxBody); again.status != 409 {
		t.Fatalf("second submission = %d %v", again.status, again.body)
	}
}

// Q03 through the API: cancel is idempotent and 404s unknown investigations.
func TestInvestigation_Cancel(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil)))
	items, _ := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil).body["items"].([]any)
	inc := items[0].(map[string]any)["id"].(string)
	id := startInvestigation(t, ts, inc, "k1", adminToken, `{"mode":"reproduce_only"}`).body["investigation_id"].(string)

	for i := range 2 {
		r := call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil)
		if r.status != 202 || r.body["state"] != "CANCELLED" {
			t.Fatalf("cancel %d = %d %v", i+1, r.status, r.body)
		}
	}
	if r := call(t, ts, http.MethodPost, "/api/v1/investigations/inv_nope/cancel", adminToken, nil); r.status != 404 {
		t.Fatalf("unknown = %d", r.status)
	}
	// A cancelled investigation is no longer active: a new one may start.
	if r := startInvestigation(t, ts, inc, "k2", adminToken, `{"mode":"reproduce_only"}`); r.status != 202 {
		t.Fatalf("start after cancel = %d %v", r.status, r.body)
	}
}

// Q04: manifest, feasibility and events read back what the worker stored.
func TestInvestigation_ReadModels(t *testing.T) {
	ts := newAPI(t)
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil)))
	items, _ := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil).body["items"].([]any)
	inc := items[0].(map[string]any)["id"].(string)
	id := startInvestigation(t, ts, inc, "k1", adminToken, `{"mode":"reproduce_only"}`).body["investigation_id"].(string)

	for _, path := range []string{"/manifest", "/feasibility"} {
		if r := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+path, adminToken, nil); r.status != 404 || r.code() != "NO_MANIFEST_YET" {
			t.Fatalf("%s before manifest = %d %v", path, r.status, r.body)
		}
		if r := call(t, ts, http.MethodGet, "/api/v1/investigations/inv_nope"+path, adminToken, nil); r.status != 404 || r.code() != "NOT_FOUND" {
			t.Fatalf("%s unknown = %d %v", path, r.status, r.body)
		}
	}

	pool := poolFor(t, ts)
	inputs := `{"auth_context":{"status":"MISSING","required":false,"on_code_path":true},"clock":{"status":"CAPTURED","required":true},"request_body":{"status":"CAPTURED","required":true}}`
	if _, err := pool.Exec(t.Context(), `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_r', $1, 1, '{"manifest_version":1}', 'sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff', 'APPROXIMATE', $2)`, id, inputs); err != nil {
		t.Fatal(err)
	}
	m := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/manifest", adminToken, nil)
	if m.status != 200 || m.body["manifest_id"] != "man_r" || m.body["manifest_version"] != 1.0 || m.body["fidelity"] != "APPROXIMATE" {
		t.Fatalf("manifest = %d %v", m.status, m.body)
	}
	f := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/feasibility", adminToken, nil)
	fin, _ := f.body["inputs"].([]any)
	if f.status != 200 || f.body["fidelity"] != "APPROXIMATE" || f.body["requires_confirmation"] != true || f.body["can_replay"] != true || len(fin) != 3 {
		t.Fatalf("feasibility = %d %v", f.status, f.body)
	}
	first := fin[0].(map[string]any)
	if first["name"] != "auth_context" || first["status"] != "MISSING" || first["note"] != "lowers fidelity" {
		t.Fatalf("first input = %v", first)
	}

	// Events: Cancel writes one; polling returns it, and nothing after its sequence.
	call(t, ts, http.MethodPost, "/api/v1/investigations/"+id+"/cancel", adminToken, nil)
	ev := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/events?after=0", adminToken, nil)
	list, _ := ev.body["items"].([]any)
	if ev.status != 200 || len(list) != 1 || list[0].(map[string]any)["event_type"] != "status" {
		t.Fatalf("events = %d %v", ev.status, ev.body)
	}
	seq := int(list[0].(map[string]any)["sequence"].(float64))
	next := call(t, ts, http.MethodGet, "/api/v1/investigations/"+id+"/events?after="+itoa(seq), adminToken, nil)
	if more, _ := next.body["items"].([]any); next.status != 200 || len(more) != 0 {
		t.Fatalf("events after %d = %v", seq, next.body)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
