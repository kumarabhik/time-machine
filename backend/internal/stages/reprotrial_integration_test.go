package stages_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/worker"
)

// P2-08 with the real engine: the zero-installments baseline replayed 3 times, each on a fresh
// sandbox and clone. The demo is deterministic by construction (frozen clock, seeded RNG, fresh
// clones, §35.3), so every run must reproduce. Needs the Docker stack.
func TestReproductionTrialRealReplays(t *testing.T) {
	e := engine(t)
	pool, d, _ := branchCase(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE investigations SET reproduction_status = 'MATCHED' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	svc := &reprotrial.Service{Pool: pool}
	tr, err := svc.Start(ctx, "prj_1", "inv_1", "usr_1", 3)
	if err != nil {
		t.Fatal(err)
	}
	r := &reprotrial.Runner{Pool: pool, Regs: d.Regs, Replayer: reprotrial.EngineReplay{Scenario: d.Scenario, Engine: e}}
	w := &worker.Worker{Queue: &queue.Queue{Pool: pool}, ID: "w1", Lease: 60 * time.Second,
		Handlers: map[string]worker.Handler{queue.JobReproTrial: r.Handle}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for i := 0; i < 3; i++ {
		if did, err := w.RunOnce(ctx); !did || err != nil {
			t.Fatalf("run %d: did %v err %v", i+1, did, err)
		}
	}
	items, err := svc.List(ctx, "prj_1", "inv_1")
	if err != nil || len(items) != 1 {
		t.Fatalf("items %+v err %v", items, err)
	}
	got := items[0]
	for _, run := range got.Runs {
		t.Logf("run %d: %s %s %d ms: %s", run.No, run.Status, run.OutcomeClass, run.DurationMS, run.Reason)
	}
	if got.ID != tr.ID || got.Summary == nil {
		t.Fatalf("trial %+v", got)
	}
	t.Logf("%s: %s", got.Summary.Classification, got.Summary.Statement)
	if got.Status != reprotrial.StatusCompleted || got.Summary.Classification != reprotrial.EveryRun || got.Summary.Rate.Reproduced != 3 {
		t.Fatalf("summary %+v", got.Summary)
	}
	if st, _ := status(t, pool); st != "ANALYZING" {
		t.Errorf("investigation moved to %s", st)
	}
}
