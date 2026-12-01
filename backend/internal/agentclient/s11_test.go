package agentclient

// X04 S11 (design §33.19, §33.9): the worker crashes after the model answered and before it used
// the answer. tests/deploy/s11_crash_after_response.sh runs phase 1 against a real agent service
// (fake provider, live mode), restarts that service, then runs phase 2: the retried call, with the
// same idempotency key, must get the very answer phase 1 got. Skipped unless the script runs it.

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/storage"
)

func TestS11_ARetryAfterACrashGetsTheSameAnswer(t *testing.T) {
	url, phase, out := os.Getenv("TM_S11_AGENTS_URL"), os.Getenv("TM_S11_PHASE"), os.Getenv("TM_S11_OUT")
	if url == "" || out == "" || (phase != "1" && phase != "2") {
		t.Skip("run by tests/deploy/s11_crash_after_response.sh")
	}
	c, err := New(repoRoot(t), url)
	if err != nil {
		t.Fatal(err)
	}
	call := Call{
		Role: "detective", InvestigationID: "inv_s11", PromptVersion: "detective/v1", PolicyVersion: "v3.1",
		Model: agentkey.Model{Name: "fake", MaxOutputTokens: 2000}, LLMMode: "live", Deadline: 30 * time.Second,
		Evidence: evidence(t), Fields: map[string]any{"incident_summary": "500 on POST /api/payments"},
	}
	resp, err := c.Do(context.Background(), call)
	if err != nil {
		t.Fatalf("phase %s: %v", phase, err)
	}
	// The same answer means the same JSON value: the store may re-serialize it (sorted keys).
	var body any
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		t.Fatal(err)
	}
	digest, err := storage.CanonicalDigest(body)
	if err != nil {
		t.Fatal(err)
	}
	got := resp.ReplayKey + " " + digest
	if phase == "1" {
		// The worker "crashes" here: the answer is never used, only remembered by this test.
		if err := os.WriteFile(out, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("the retry after a crash got a different answer:\n got  %s\n want %s", got, want)
	}
}
