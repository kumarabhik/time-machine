package stages_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"timemachine/backend/internal/stages"
)

// detectiveWithExperiments answers with two hypotheses carrying runnable experiments: H1 fixes the
// suspected input (installments 0 -> 2), H2 changes an unrelated field (amount).
func detectiveWithExperiments(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		ev := req["evidence"].([]any)[0].(map[string]any)["id"]
		h := func(id, change string, override map[string]any) map[string]any {
			return map[string]any{"id": id, "hypothesis": change, "observation": "divide by zero", "evidence": []any{ev},
				"contradicting_evidence": []any{}, "status": "SUSPECTED",
				"experiment": map[string]any{"change": change, "predicted_outcome": "no panic", "request_override": override}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"role": "detective",
			"meta": map[string]any{"provenance": "REPLAY", "replay_key": req["meta"].(map[string]any)["replay_key"], "model": "recorded",
				"recording": map[string]any{"origin": "hand-authored", "model": "test", "recorded_at": "2026-11-26T00:00:00Z",
					"prompt_hash": "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}},
			"hypotheses": []any{
				h("H1", "installments: 0 -> 2", map[string]any{"body": map[string]any{"installments": 2}}),
				h("H2", "amount: 1000 -> 2000", map[string]any{"body": map[string]any{"amount": 2000}}),
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// J06 / M4: on the real failing commit, the experiment that removes the suspected input makes the
// divide-by-zero disappear (EXPERIMENTALLY_SUPPORTED); the unrelated change does not.
func TestExperimentsOnRealCommit(t *testing.T) {
	e := engine(t)
	pool, d := analyzingCase(t, detectiveWithExperiments(t), false)
	d.Engine = e
	if err := runOne(t, pool, d); err != nil { // analyze
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil { // experiment
		t.Fatal(err)
	}
	ctx := context.Background()
	got := map[string]string{}
	rows, err := pool.Query(ctx, `SELECT hypothesis_key, status FROM hypotheses WHERE investigation_id = 'inv_1'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, s string
		_ = rows.Scan(&k, &s)
		got[k] = s
	}
	rows.Close()
	var runs int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM sandbox_runs WHERE run_type = 'CAUSAL_EXPERIMENT'`).Scan(&runs)
	var reasons []string
	r2, _ := pool.Query(ctx, `SELECT payload->>'hypothesis' || ': ' || (payload->>'result') || ' - ' || (payload->>'reason')
		FROM investigation_events WHERE payload->>'run_type' = 'CAUSAL_EXPERIMENT' ORDER BY sequence`)
	for r2.Next() {
		var s string
		_ = r2.Scan(&s)
		reasons = append(reasons, s)
	}
	r2.Close()
	t.Logf("hypotheses %v, runs %d, %v", got, runs, reasons)
	if got["H1"] != "EXPERIMENTALLY_SUPPORTED" || got["H2"] != "SUSPECTED" || runs != 2 {
		t.Fatalf("hypotheses %v, runs %d", got, runs)
	}
	var confidence string
	if err := pool.QueryRow(ctx, `SELECT causal_confidence FROM investigations WHERE id = 'inv_1'`).Scan(&confidence); err != nil {
		t.Fatal(err)
	}
	if confidence != "EXPERIMENTALLY_SUPPORTED" {
		t.Errorf("causal_confidence = %s after a supported experiment, want EXPERIMENTALLY_SUPPORTED (S24)", confidence)
	}
	led := ledgerLines(t, pool)
	if !hasLine(led, "causal_experiment H1=PASS") || !hasLine(led, "causal_experiment H2=FAIL") || !hasLine(led, "detective_hypothesis H1 (REPLAY)=INFO") {
		t.Fatalf("ledger %v", led)
	}
	if st, _ := status(t, pool); st != "ANALYZING" || jobs(t, pool, stages.JobTrial) != 0 {
		t.Fatalf("state %s", st)
	}
}
