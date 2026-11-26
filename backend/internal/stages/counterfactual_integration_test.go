package stages_test

import (
	"context"
	"path/filepath"
	"testing"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/stages"
)

// J07 / M5: with the commit history imported, the manifest knows c1's parent (c0, the correct
// version). Same scenario, fixture, seed and clock on c0: the failure does not occur, which
// supports a code regression introduced by c1.
func TestCounterfactualPreviousCommitPasses(t *testing.T) {
	e := engine(t)
	pool := seedCase(t, caseOpts{withDeployment: true, allowApproximate: true})
	ctx := context.Background()
	if _, err := repository.Import(ctx, pool, "rep_1", filepath.Join(repoRoot(t), "var", "repos", "payment-service")); err != nil {
		t.Fatal(err)
	}
	d := deps(t, pool)
	d.Engine = e
	if err := runOne(t, pool, d); err != nil { // manifest
		t.Fatal(err)
	}
	for _, s := range []string{
		`UPDATE jobs SET status = 'COMPLETED' WHERE investigation_id = 'inv_1'`,
		`UPDATE investigations SET status = 'ANALYZING' WHERE id = 'inv_1'`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: stages.JobCounterfactual, IdempotencyKey: "cf"}); err != nil {
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	var result, reason, commit, class string
	if err := pool.QueryRow(ctx, `SELECT payload->>'result', payload->>'reason', payload->>'commit' FROM investigation_events
		WHERE payload->>'run_type' = 'PREVIOUS_COMMIT'`).Scan(&result, &reason, &commit); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `SELECT rr.outcome_class FROM replay_results rr JOIN sandbox_runs sr ON sr.id = rr.sandbox_run_id WHERE sr.run_type = 'PREVIOUS_COMMIT'`).Scan(&class)
	t.Logf("%s on %s (%s): %s", result, commit[:12], class, reason)
	if result != stages.PreviousPasses || commit != demoSHAs(t)["c0"] || class != "HTTP_422" {
		t.Fatalf("result %s commit %s class %s", result, commit, class)
	}
	if led := ledgerLines(t, pool); !hasLine(led, "counterfactual_previous_commit=INFO") {
		t.Fatalf("ledger %v", led)
	}
	if st, _ := status(t, pool); st != "ANALYZING" {
		t.Fatalf("state %s", st)
	}
}
