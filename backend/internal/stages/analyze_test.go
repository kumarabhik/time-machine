package stages_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/stages"
)

// fakeDetective answers like the agent service: the contract's example, keyed to the request,
// citing evidence the request contained (or cite, when set).
func fakeDetective(t *testing.T, cite string, errorCode string, seen *map[string]any) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "contracts", "examples", "agent-io.examples.json"))
	if err != nil {
		t.Fatal(err)
	}
	var examples []map[string]any
	_ = json.Unmarshal(b, &examples)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if seen != nil {
			*seen = req
		}
		if errorCode != "" {
			_ = json.NewEncoder(w).Encode(map[string]string{"error_code": errorCode, "message": "x"})
			return
		}
		resp := examples[0]
		resp["meta"].(map[string]any)["replay_key"] = req["meta"].(map[string]any)["replay_key"]
		first := req["evidence"].([]any)[0].(map[string]any)["id"].(string)
		if cite != "" {
			first = cite
		}
		for _, h := range resp["hypotheses"].([]any) {
			h.(map[string]any)["evidence"] = []any{first}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// analyzingCase builds a real manifest through the manifest stage, records a MATCHED baseline
// run, and puts the investigation in ANALYZING with an analyze job.
func analyzingCase(t *testing.T, agentURL string, trial bool) (*pgxpool.Pool, *stages.Deps) {
	t.Helper()
	pool := seedCase(t, caseOpts{withDeployment: true, allowApproximate: true})
	d := deps(t, pool)
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, outcome)
		 SELECT 'run_b', id, 'BASELINE', 'COMPLETED', '{"steps":[{"id":"request","status":500}],"timings":[1],"image":"tm-app:x"}' FROM replay_manifests WHERE investigation_id = 'inv_1'`,
		`INSERT INTO replay_results (id, sandbox_run_id, expected_outcome, actual_outcome, outcome_class, reproduction_status)
		 VALUES ('rr_b', 'run_b', '{}', '{}', 'HTTP_500_RECOVERED', 'MATCHED')`,
		`UPDATE jobs SET status = 'COMPLETED' WHERE investigation_id = 'inv_1'`,
		`UPDATE investigations SET status = 'ANALYZING' WHERE id = 'inv_1'`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: stages.JobAnalyze, IdempotencyKey: "analyze:inv_1"}); err != nil {
		t.Fatal(err)
	}
	client, err := agentclient.New(repoRoot(t), agentURL)
	if err != nil {
		t.Fatal(err)
	}
	d.Agents = &stages.AgentConfig{Client: client, LLMMode: "replay", Model: agentkey.Model{Name: "recorded", MaxOutputTokens: 2000},
		PromptVersions: map[string]string{"detective": "detective-v1"}, PolicyVersion: "v3.1", Deadline: 30 * time.Second}
	d.TrialInstalled = trial
	return pool, d
}

func TestAnalyzeRecordsHypotheses(t *testing.T) {
	var req map[string]any
	pool, d := analyzingCase(t, fakeDetective(t, "", "", &req), false)
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	// M2: the evidence the Detective saw.
	kinds := map[string]bool{}
	for _, e := range req["evidence"].([]any) {
		item := e.(map[string]any)
		kinds[item["kind"].(string)] = true
		if strings.Contains(item["content"].(string), "inv_1") {
			t.Errorf("evidence leaks an install-specific id: %v", item["content"])
		}
	}
	for _, k := range []string{"request", "error", "replay_observation", "commit_diff", "source_file"} {
		if !kinds[k] {
			t.Errorf("evidence kind %s missing (got %v)", k, kinds)
		}
	}
	if !strings.Contains(req["incident_summary"].(string), "integer divide by zero") {
		t.Errorf("summary %q", req["incident_summary"])
	}
	// M3: hypotheses stored with provenance, an agent message event, state unchanged.
	var n int
	var prov string
	_ = pool.QueryRow(context.Background(), `SELECT count(*), min(provenance) FROM hypotheses WHERE investigation_id = 'inv_1'`).Scan(&n, &prov)
	st, _ := status(t, pool)
	got := events(t, pool)
	if n == 0 || prov != "REPLAY" || st != "ANALYZING" || !strings.HasPrefix(strings.Join(got, ","), "status:COLLECTING_EVIDENCE") {
		t.Fatalf("hypotheses=%d provenance=%s state=%s events=%v", n, prov, st, got)
	}
	var origin string
	_ = pool.QueryRow(context.Background(), `SELECT payload->'recording'->>'origin' FROM investigation_events WHERE event_type = 'agent_message'`).Scan(&origin)
	if origin != "hand-authored" {
		t.Fatalf("agent message recording origin = %q (F-9 label must reach the UI)", origin)
	}
}

func TestAnalyzeHandsOverToTrialWhenInstalled(t *testing.T) {
	pool, d := analyzingCase(t, fakeDetective(t, "", "", nil), true)
	if err := runOne(t, pool, d); err != nil { // analyze
		t.Fatal(err)
	}
	if st, _ := status(t, pool); st != "ANALYZING" || jobs(t, pool, stages.JobExperiment) != 1 {
		t.Fatalf("after analyze: state %s, experiment jobs %d", st, jobs(t, pool, stages.JobExperiment))
	}
	if err := runOne(t, pool, d); err != nil { // experiment (no runnable override: nothing to run)
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil { // counterfactual (history not imported: unavailable, nothing to run)
		t.Fatal(err)
	}
	var cf string
	_ = pool.QueryRow(context.Background(), `SELECT payload->>'result' FROM investigation_events WHERE payload->>'run_type' = 'PREVIOUS_COMMIT'`).Scan(&cf)
	if cf != stages.PreviousUnavailable {
		t.Fatalf("counterfactual result %q", cf)
	}
	if st, _ := status(t, pool); st != "GENERATING_PATCH" || jobs(t, pool, stages.JobTrial) != 1 {
		t.Fatalf("state %s, trial jobs %d", st, jobs(t, pool, stages.JobTrial))
	}
}

func TestAnalyzeFailsClosed(t *testing.T) {
	cases := map[string]string{
		"replay miss":            fakeDetective(t, "", "RECORDED_RESPONSE_UNAVAILABLE", nil),
		"cites unknown evidence": fakeDetective(t, "E999", "", nil),
	}
	for name, url := range cases {
		t.Run(name, func(t *testing.T) {
			pool, d := analyzingCase(t, url, false)
			_ = runOne(t, pool, d)
			var n int
			_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM hypotheses`).Scan(&n)
			if st, _ := status(t, pool); st != "FAILED" || n != 0 {
				t.Fatalf("state %s, hypotheses %d", st, n)
			}
		})
	}
}
