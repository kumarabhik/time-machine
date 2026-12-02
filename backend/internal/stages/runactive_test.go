package stages_test

import (
	"context"
	"testing"
	"time"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/stages"
)

func TestRunActiveMatchesExactJobAndToken(t *testing.T) {
	pool := seedDemo(t)
	ctx := context.Background()
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "reproduce", IdempotencyKey: "r1"}); err != nil {
		t.Fatal(err)
	}
	l, err := (&queue.Queue{Pool: pool}).Claim(ctx, "w1", time.Minute)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	gen := int(l.Token)
	cases := []struct {
		ref  sandbox.RunRef
		want bool
	}{
		{sandbox.RunRef{RunID: l.JobID, Generation: gen}, true},
		{sandbox.RunRef{RunID: l.JobID + "_h1", Generation: gen}, true}, // its causal experiment
		{sandbox.RunRef{RunID: l.JobID + "_br", Generation: gen}, true}, // a branching timeline
		{sandbox.RunRef{RunID: l.JobID, Generation: gen - 1}, false},    // a stale generation of the same job
		{sandbox.RunRef{RunID: "job_0000000000000000", Generation: gen}, false},
	}
	for _, c := range cases {
		if got := stages.RunActive(ctx, pool, c.ref); got != c.want {
			t.Errorf("RunActive(%v) = %v, want %v", c.ref, got, c.want)
		}
	}
	if err := (&queue.Queue{Pool: pool}).Complete(ctx, l, nil); err != nil {
		t.Fatal(err)
	}
	if stages.RunActive(ctx, pool, sandbox.RunRef{RunID: l.JobID, Generation: gen}) {
		t.Error("a completed job's run is still active")
	}
}
