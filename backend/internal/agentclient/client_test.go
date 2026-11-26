package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"timemachine/backend/internal/agentkey"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// detectiveExample is the contract's own example response.
func detectiveExample(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "contracts", "examples", "agent-io.examples.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all []map[string]any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	return all[0]
}

func evidence(t *testing.T) []agentkey.Labeled {
	t.Helper()
	l, err := agentkey.Label([]agentkey.Evidence{
		{Kind: "error", Content: "runtime.Error: integer divide by zero at payment/installment.go:12"},
		{Kind: "request", Content: `POST /api/payments {"installments":0}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func call(t *testing.T) Call {
	return Call{
		Role: "detective", InvestigationID: "inv_1", PromptVersion: "detective/v1", PolicyVersion: "v3.1",
		Model: agentkey.Model{Name: "recorded", MaxOutputTokens: 2000}, LLMMode: "replay", Deadline: 30 * time.Second,
		Evidence: evidence(t), Fields: map[string]any{"incident_summary": "500 on POST /api/payments"},
	}
}

// fakeService answers with mutate(example, request).
func fakeService(t *testing.T, mutate func(resp, req map[string]any)) (*Client, *atomic.Int32, *[]map[string]any) {
	t.Helper()
	var hits atomic.Int32
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		reqs = append(reqs, req)
		resp := detectiveExample(t)
		resp["meta"].(map[string]any)["replay_key"] = req["meta"].(map[string]any)["replay_key"]
		if mutate != nil {
			mutate(resp, req)
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	c, err := New(repoRoot(t), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c, &hits, &reqs
}

func TestDoValidatesAndMatchesTheRequest(t *testing.T) {
	c, _, reqs := fakeService(t, nil)
	resp, err := c.Do(context.Background(), call(t))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provenance != "REPLAY" || len(resp.Recording) == 0 || resp.Role != "detective" {
		t.Fatalf("response %+v", resp)
	}
	meta := (*reqs)[0]["meta"].(map[string]any)
	if meta["replay_key"] != resp.ReplayKey || meta["deadline_ms"].(float64) > 30000 || meta["idempotency_key"] == "" {
		t.Fatalf("sent meta %v", meta)
	}
	// The same call is the same call: identical replay and idempotency keys.
	if _, err := c.Do(context.Background(), call(t)); err != nil {
		t.Fatal(err)
	}
	meta2 := (*reqs)[1]["meta"].(map[string]any)
	if meta2["replay_key"] != meta["replay_key"] || meta2["idempotency_key"] != meta["idempotency_key"] {
		t.Fatalf("keys differ between identical calls: %v vs %v", meta, meta2)
	}
}

// RQ-10 (Kiro): Defense and Prosecutor requests carry no evidence, so before the fix their
// replay key ignored the request fields and two different Defense calls asked for the same
// recording. The key and the idempotency key must change with any request field.
func TestReplayKeyCoversRequestFields(t *testing.T) {
	c, _, reqs := fakeService(t, nil)
	defense := func(feedback string) Call {
		return Call{
			Role: "defense", InvestigationID: "inv_1", PromptVersion: "defense/v1", PolicyVersion: "v3.1",
			Model: agentkey.Model{Name: "recorded", MaxOutputTokens: 2000}, LLMMode: "replay", Deadline: 30 * time.Second,
			Attempt: 2, CandidateHash: "",
			Fields: map[string]any{
				"hypotheses":     detectiveExample(t)["hypotheses"],
				"editable_files": []any{map[string]any{"path": "payment/installment.go", "content": "package payment\n"}},
				"feedback":       []any{feedback},
			},
		}
	}
	// The fake answers with a Detective example, so the calls fail the role check; only the
	// sent keys matter here.
	_, _ = c.Do(context.Background(), defense("case P3 failed: status 500 not in [400 422]"))
	_, _ = c.Do(context.Background(), defense("case P4 failed: accounts changed"))
	_, _ = c.Do(context.Background(), defense("case P3 failed: status 500 not in [400 422]"))
	if len(*reqs) != 3 {
		t.Fatalf("sent %d requests, want 3 (were they refused before sending?)", len(*reqs))
	}
	meta := func(i int) map[string]any { return (*reqs)[i]["meta"].(map[string]any) }
	if meta(0)["replay_key"] == meta(1)["replay_key"] {
		t.Fatalf("two Defense calls with different feedback share replay key %v", meta(0)["replay_key"])
	}
	if meta(0)["idempotency_key"] == meta(1)["idempotency_key"] {
		t.Fatal("two different Defense calls share an idempotency key")
	}
	if meta(0)["replay_key"] != meta(2)["replay_key"] || meta(0)["idempotency_key"] != meta(2)["idempotency_key"] {
		t.Fatal("identical Defense calls got different keys")
	}
}

func TestDoRefusesWrongOrInvalidAnswers(t *testing.T) {
	cases := map[string]struct {
		mutate func(resp, req map[string]any)
		want   error
	}{
		"another request's recording": {func(resp, _ map[string]any) {
			resp["meta"].(map[string]any)["replay_key"] = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		}, ErrWrongAnswer},
		"LIVE answer in replay mode": {func(resp, _ map[string]any) {
			m := resp["meta"].(map[string]any)
			m["provenance"] = "LIVE"
			delete(m, "recording")
		}, ErrWrongAnswer},
		"wrong role": {func(resp, _ map[string]any) {
			resp["role"] = "defense"
		}, ErrInvalidResponse},
		"schema-invalid": {func(resp, _ map[string]any) { delete(resp, "hypotheses") }, ErrInvalidResponse},
		"REPLAY without recording origin": {func(resp, _ map[string]any) {
			delete(resp["meta"].(map[string]any), "recording")
		}, ErrInvalidResponse},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cl, _, _ := fakeService(t, c.mutate)
			if _, err := cl.Do(context.Background(), call(t)); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestDoReturnsServiceErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error_code":"RECORDED_RESPONSE_UNAVAILABLE","message":"no recording for this key"}`))
	}))
	defer srv.Close()
	c, err := New(repoRoot(t), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(context.Background(), call(t))
	if !IsUnavailableRecording(err) {
		t.Fatalf("err = %v, want RECORDED_RESPONSE_UNAVAILABLE", err)
	}
}

func TestDoRefusesBeforeSending(t *testing.T) {
	c, hits, _ := fakeService(t, nil)
	bad := call(t)
	delete(bad.Fields, "incident_summary") // required by DetectiveRequest
	if _, err := c.Do(context.Background(), bad); err == nil {
		t.Fatal("invalid request sent")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := c.Do(ctx, call(t)); err == nil {
		t.Fatal("call with no time left sent")
	}
	if hits.Load() != 0 {
		t.Fatalf("service was called %d times", hits.Load())
	}
}
