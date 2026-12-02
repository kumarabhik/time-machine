package stages_test

import (
	"context"
	"encoding/json"
	"testing"

	"timemachine/backend/internal/branch"
)

// P2-01 with the real engine: the same scenario on the previous commit, and on the failing commit
// with one changed request field, both with real sandboxes. Needs the Docker stack (like the
// counterfactual integration test).
func TestBranchRealReplays(t *testing.T) {
	e := engine(t)
	pool, d, _ := branchCase(t)
	d.Replayer = e
	ctx := context.Background()

	prev := create(t, pool, branch.Request{Kind: branch.KindCommit, Label: "the first commit", CommitSHA: demoSHAs(t)["c0"]})
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	over := create(t, pool, branch.Request{Kind: branch.KindRequestOverride, Label: "one installment",
		RequestOverride: json.RawMessage(`{"body":{"installments":1}}`)})
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	items, err := (&branch.Service{Pool: pool}).List(ctx, "prj_1", "inv_1")
	if err != nil || len(items) != 2 {
		t.Fatalf("branches %v, err %v", items, err)
	}
	for _, b := range items {
		if b.Status != branch.Completed || b.Result == nil {
			t.Fatalf("branch %s: %+v", b.Label, b)
		}
		t.Logf("%s (%s): %s, %s, HTTP %d: %s", b.Label, b.ID, b.Result.Comparison, b.Result.OutcomeClass, b.Result.HTTPStatus, b.Result.Reason)
		if b.Result.Comparison != branch.FailureGone {
			t.Errorf("%s: %s, want FAILURE_GONE (c0 and one installment both avoid the divide by zero)", b.Label, b.Result.Comparison)
		}
	}
	if items[0].ID != prev.ID || items[1].ID != over.ID {
		t.Errorf("order %s %s", items[0].ID, items[1].ID)
	}
	if st, _ := status(t, pool); st != "ANALYZING" {
		t.Errorf("investigation moved to %s", st)
	}
}
