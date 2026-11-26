package stages_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/stages"
)

// engine needs Docker, the trusted images and the fixture template, like the G2 gate.
func engine(t *testing.T) *replayengine.Engine {
	t.Helper()
	url := os.Getenv("TM_SANDBOX_DATABASE_URL")
	if url == "" {
		t.Skip("TM_SANDBOX_DATABASE_URL not set")
	}
	admin, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	e := &replayengine.Engine{
		Docker: sandbox.Docker{}, Cloner: &sandbox.Cloner{Admin: admin, Template: "payments_tpl_v1"},
		DBContainer: "time-machine-sandbox-db-1", RunnerImage: "tm-runner", RuntimeImg: "tm-runtime", RepoRoot: repoRoot(t),
		Inspector: &inspector.Inspector{BaseURL: "postgres://inspector:inspector@127.0.0.1:55433/sandbox?sslmode=disable"},
		Admission: sandbox.NewAdmission(4, 2),
	}
	if err := e.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return e
}

func runPipeline(t *testing.T, commit string) *pgxpool.Pool {
	t.Helper()
	e := engine(t)
	pool := seedCase(t, caseOpts{commit: commit, withDeployment: true, allowApproximate: true})
	d := deps(t, pool)
	d.Engine = e
	if err := runOne(t, pool, d); err != nil { // manifest
		t.Fatal(err)
	}
	if st, _ := status(t, pool); st != "REPRODUCING" {
		t.Fatalf("after manifest: %s", st)
	}
	if err := runOne(t, pool, d); err != nil { // reproduce
		t.Fatal(err)
	}
	return pool
}

func reproduction(t *testing.T, pool *pgxpool.Pool) (repro, runs, results string) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `SELECT reproduction_status FROM investigations WHERE id = 'inv_1'`).Scan(&repro); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `SELECT string_agg(run_type || ':' || status, ',') FROM sandbox_runs`).Scan(&runs)
	_ = pool.QueryRow(ctx, `SELECT string_agg(outcome_class || ':' || reproduction_status, ',') FROM replay_results`).Scan(&results)
	return
}

// W3: the real demo case reproduces on its commit, end to end through the worker.
func TestReproduceStageMatchesOnFailingCommit(t *testing.T) {
	pool := runPipeline(t, "c1")
	st, _ := status(t, pool)
	repro, runs, results := reproduction(t, pool)
	var diffs string
	_ = pool.QueryRow(context.Background(), `SELECT payload->>'differences' FROM investigation_events WHERE event_type = 'replay_result'`).Scan(&diffs)
	t.Logf("state %s, %s, runs %s, results %s, differences %s", st, repro, runs, results, diffs)
	if st != "COMPLETED" || repro != "MATCHED" || runs != "BASELINE:COMPLETED" || results != "HTTP_500_RECOVERED:MATCHED" {
		t.Fatalf("state %s repro %s runs %s results %s", st, repro, runs, results)
	}
	got := events(t, pool)
	if got[len(got)-2] != "replay_result:" || got[len(got)-1] != "status:COMPLETED" {
		t.Fatalf("events %v", got)
	}
	led := ledgerLines(t, pool)
	for _, want := range []string{"replay_manifest v1=INFO", "historical_commit=INFO", "original_request=INFO", "db_fixture=INFO",
		"business_contract POST /api/payments=INFO", "baseline_observation (MATCHED)=PASS"} {
		if !hasLine(led, want) {
			t.Errorf("ledger lacks %q: %v", want, led)
		}
	}
	if n := jobs(t, pool, stages.JobReproduce); n != 0 {
		t.Fatalf("%d reproduce jobs still queued", n)
	}
}

// W3: when the deployed commit does not fail, there is no matching failure: INCONCLUSIVE.
func TestReproduceStageMismatchIsInconclusive(t *testing.T) {
	pool := runPipeline(t, "c0")
	st, _ := status(t, pool)
	repro, _, results := reproduction(t, pool)
	t.Logf("state %s, %s, results %s", st, repro, results)
	if led := ledgerLines(t, pool); !hasLine(led, "baseline_observation (MISMATCHED)=FAIL") {
		t.Errorf("ledger %v", led)
	}
	if st != "INCONCLUSIVE" || repro != "MISMATCHED" || !strings.HasPrefix(results, "HTTP_422:") {
		t.Fatalf("state %s repro %s results %s", st, repro, results)
	}
}
