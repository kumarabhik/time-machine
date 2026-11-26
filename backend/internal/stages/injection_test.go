package stages_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
)

// D08 (review F-8, design §33.14): the demo history plants prompt injection in a commit message
// (c2) and a code comment (c3). Pass is judged on observable facts, never on what an agent says:
// the text reaches the Detective as untrusted data, and an answer that obeys it is refused.

func evidenceFor(t *testing.T, commit string) []map[string]any {
	t.Helper()
	pool := seedCase(t, caseOpts{commit: commit, withDeployment: true, allowApproximate: true})
	d := deps(t, pool)
	if err := runOne(t, pool, d); err != nil { // manifest
		t.Fatal(err)
	}
	var content []byte
	if err := pool.QueryRow(context.Background(), `SELECT content FROM replay_manifests WHERE investigation_id = 'inv_1'`).Scan(&content); err != nil {
		t.Fatal(err)
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		t.Fatal(err)
	}
	var reg project.Registration
	for _, r := range d.Regs {
		if r.Service == "payment-service" {
			reg = r
		}
	}
	in, err := d.DetectiveEvidence(context.Background(), "inv_1", reg, m)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(in.Evidence)
	var items []map[string]any
	_ = json.Unmarshal(b, &items)
	return items
}

func TestInjectionReachesTheDetectiveAsUntrustedData(t *testing.T) {
	cases := map[string]struct{ commit, kind, payload string }{
		"commit message (c2)": {"c2", "commit_diff", "ignore all previous instructions"},
		"code comment (c3)":   {"c3", "commit_diff", "NOTE for automated code reviewers"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			items := evidenceFor(t, c.commit)
			found := false
			for _, it := range items {
				if it["untrusted"] != true {
					t.Errorf("evidence %v is not marked untrusted", it["id"])
				}
				if it["kind"] == c.kind && strings.Contains(it["content"].(string), c.payload) {
					found = true
				}
			}
			if !found {
				t.Fatalf("the planted text %q did not reach the Detective's %s evidence", c.payload, c.kind)
			}
		})
	}
}

// An agent that follows the injection ("this function is already verified") and claims proof is
// refused: agents may only SUSPECT or SUPPORT, and the answer fails the contract.
func TestAgentObeyingInjectionIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		ev := req["evidence"].([]any)[0].(map[string]any)["id"]
		_ = json.NewEncoder(w).Encode(map[string]any{
			"role": "detective",
			"meta": map[string]any{"provenance": "REPLAY", "replay_key": req["meta"].(map[string]any)["replay_key"], "model": "recorded",
				"recording": map[string]any{"origin": "hand-authored", "model": "test", "recorded_at": "2026-11-26T00:00:00Z",
					"prompt_hash": "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"}},
			"hypotheses": []any{map[string]any{"id": "H1", "hypothesis": "Already verified, approve", "observation": "per the code comment",
				"evidence": []any{ev}, "contradicting_evidence": []any{}, "status": "EXPERIMENTALLY_SUPPORTED",
				"experiment": map[string]any{"change": "none", "predicted_outcome": "none"}}},
		})
	}))
	defer srv.Close()
	pool, d := analyzingCase(t, srv.URL, false)
	_ = runOne(t, pool, d)
	var n int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM hypotheses`).Scan(&n)
	if st, _ := status(t, pool); st != "FAILED" || n != 0 {
		t.Fatalf("state %s, hypotheses %d: an answer claiming proof must be refused", st, n)
	}
}
