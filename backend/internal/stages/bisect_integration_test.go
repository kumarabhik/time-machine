package stages_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"timemachine/backend/internal/bisect"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/worker"
)

// P2-03 (Claude Code CB2) on the real demo history and real sandboxes: the zero-installments incident
// reproduced on c3 (MATCHED), bisected from c0. c0 passes, c1 introduced the defect, so the bisect
// verifies c0 and tests the midpoint c1: FOUND, c1 first failing, c0 last passing.
func TestBisectFindsTheCommitThatIntroducedTheDefect(t *testing.T) {
	pool := runPipeline(t, "c3")
	repro, _, _ := reproduction(t, pool)
	if repro != "MATCHED" {
		t.Fatalf("baseline on c3: %s", repro)
	}
	ctx := context.Background()
	for _, s := range []string{
		`UPDATE jobs SET status = 'COMPLETED' WHERE investigation_id = 'inv_1'`,
		`UPDATE investigations SET status = 'COMPLETED', completed_at = now() WHERE id = 'inv_1'`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	d := deps(t, pool)
	d.Engine = engine(t)
	sha := demoSHAs(t)
	svc := &bisect.Service{Pool: pool, RepoRoot: d.RepoRoot, Regs: d.Regs}
	if _, err := svc.Start(ctx, bisect.StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: sha["c0"]}); err != nil {
		t.Fatal(err)
	}
	r := &bisect.Runner{Pool: pool, RepoRoot: d.RepoRoot, Regs: d.Regs, Replayer: bisect.EngineReplayer{Stages: d}}
	w := &worker.Worker{Queue: &queue.Queue{Pool: pool}, ID: "w1", Lease: 30 * time.Second,
		Handlers: map[string]worker.Handler{bisect.JobBisect: r.Handle}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for i := 0; ; i++ {
		did, err := w.RunOnce(ctx)
		if err != nil {
			t.Fatalf("job %d: %v", i, err)
		}
		if !did {
			break
		}
	}

	v, err := svc.Get(ctx, "prj_1", "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range v.Steps {
		t.Logf("step %d %s position %d: %s (%s) runs %+v", s.Number, s.Commit[:12], s.Position, s.Outcome, s.Reason, s.Runs)
	}
	t.Logf("%s: last good %s, first bad %s, %s", v.Status, v.LastGood, v.FirstBad, v.EvidenceHash)
	if v.Status != bisect.StatusFound || v.LastGood != sha["c0"] || v.FirstBad != sha["c1"] || len(v.Steps) != 2 {
		t.Fatalf("%+v", v)
	}
	if v.Steps[0].Outcome != bisect.Pass || v.Steps[1].Outcome != bisect.Fail || len(v.Steps[0].Runs) != 2 || len(v.Steps[1].Runs) != 2 {
		t.Fatalf("steps %+v", v.Steps)
	}
	if led := ledgerLines(t, pool); !hasLine(led, "bisect=INFO") {
		t.Fatalf("ledger %v", led)
	}
}
