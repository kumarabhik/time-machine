package stages_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/branch"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/stages"
)

// fakeReplayer stands in for the Docker engine: it answers with what the test says the replayed
// code did, and records how it was called.
type fakeReplayer struct {
	calls  []replayCall
	answer func(commit string, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error)
}

type replayCall struct {
	commit, runID string
	generation    int
	scenario      replayengine.Scenario
}

func (f *fakeReplayer) ReplayScenario(_ context.Context, _ project.Registration, commit string, _ map[string][]byte, runID string, generation int, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	f.calls = append(f.calls, replayCall{commit, runID, generation, sc})
	return f.answer(commit, sc)
}

// expectedSignature is the incident's strict signature from the stored manifest.
func expectedSignature(t *testing.T, pool *pgxpool.Pool) replay.Signature {
	t.Helper()
	var content []byte
	if err := pool.QueryRow(context.Background(), `SELECT content FROM replay_manifests WHERE investigation_id = 'inv_1'`).Scan(&content); err != nil {
		t.Fatal(err)
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		t.Fatal(err)
	}
	return m.ExpectedFailure.StrictSignature
}

// branchCase is an investigation with a real manifest (built by the manifest stage) that has
// reproduced its baseline and is ANALYZING; no job is left in the queue.
func branchCase(t *testing.T) (*pgxpool.Pool, *stages.Deps, *fakeReplayer) {
	t.Helper()
	pool := seedCase(t, caseOpts{withDeployment: true, allowApproximate: true})
	d := deps(t, pool)
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`UPDATE jobs SET status = 'COMPLETED' WHERE investigation_id = 'inv_1'`,
		`UPDATE investigations SET status = 'ANALYZING' WHERE id = 'inv_1'`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeReplayer{}
	d.Replayer = f
	return pool, d, f
}

func create(t *testing.T, pool *pgxpool.Pool, req branch.Request) branch.Branch {
	t.Helper()
	b, _, err := (&branch.Service{Pool: pool}).Create(context.Background(), "prj_1", "inv_1", req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func only(t *testing.T, pool *pgxpool.Pool) branch.Branch {
	t.Helper()
	items, err := (&branch.Service{Pool: pool}).List(context.Background(), "prj_1", "inv_1")
	if err != nil || len(items) != 1 {
		t.Fatalf("branches %v, err %v", items, err)
	}
	return items[0]
}

func gone(commit string, _ replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	return replayengine.ScenarioOutcome{Signature: replay.Signature{CommitSHA: commit, OutcomeClass: "HTTP_422", Operation: "POST /api/payments"}}, nil
}

var branchRun = regexp.MustCompile(`^job_[0-9a-f]{16}_br$`)

// A request branch replays the failing commit with exactly the named change, and the result is
// the strict comparison; the investigation itself is left alone.
func TestBranchRequestOverrideFailureGone(t *testing.T) {
	pool, d, f := branchCase(t)
	f.answer = gone
	failing := demoSHAs(t)["c1"]
	b := create(t, pool, branch.Request{Kind: branch.KindRequestOverride, Label: "one installment",
		RequestOverride: json.RawMessage(`{"body":{"installments":1}}`)})
	var versionBefore int
	_ = pool.QueryRow(context.Background(), `SELECT version FROM investigations WHERE id = 'inv_1'`).Scan(&versionBefore)

	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("replays = %d, want 1", len(f.calls))
	}
	c := f.calls[0]
	if c.commit != failing {
		t.Errorf("replayed %s, want the failing commit %s", c.commit, failing)
	}
	if !branchRun.MatchString(c.runID) || c.generation < 1 {
		t.Errorf("run %q generation %d: the run ID must derive from the job so cleanup and the reaper can find it", c.runID, c.generation)
	}
	var sent string
	for _, s := range c.scenario.Steps {
		if s.ID == c.scenario.FailingStep {
			sent = string(s.Request.Body)
		}
	}
	if !strings.Contains(sent, `"installments":1`) || !strings.Contains(sent, `"customer_id"`) {
		t.Errorf("the failing request body was %s: want the captured body with installments 1", sent)
	}

	got := only(t, pool)
	if got.ID != b.ID || got.Status != branch.Completed || got.Result == nil || got.Result.Comparison != branch.FailureGone || got.CompletedAt == nil {
		t.Fatalf("branch %+v result %+v", got, got.Result)
	}
	if got.Result.OutcomeClass != "HTTP_422" || got.Result.CommitSHA != failing || got.Result.RunID == "" || !strings.HasPrefix(got.Result.SignatureHash, "sha256:") {
		t.Errorf("result %+v", got.Result)
	}
	var runType, runCommit string
	var results int
	if err := pool.QueryRow(context.Background(), `SELECT run_type, commit_sha FROM sandbox_runs WHERE id = $1`, got.Result.RunID).Scan(&runType, &runCommit); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM replay_results WHERE sandbox_run_id = $1`, got.Result.RunID).Scan(&results)
	if runType != "BRANCH" || runCommit != failing || results != 1 {
		t.Errorf("run %s on %s with %d replay results", runType, runCommit, results)
	}
	if led := ledgerLines(t, pool); !hasLine(led, "branch "+b.ID+"=INFO") {
		t.Errorf("ledger %v", led)
	}
	var ev, ver int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM investigation_events WHERE payload->>'run_type' = 'BRANCH' AND payload->>'branch_id' = $1
		AND payload->>'comparison' = 'FAILURE_GONE'`, b.ID).Scan(&ev)
	_ = pool.QueryRow(context.Background(), `SELECT version FROM investigations WHERE id = 'inv_1'`).Scan(&ver)
	if st, _ := status(t, pool); ev != 1 || st != "ANALYZING" || ver != versionBefore {
		t.Errorf("events %d state %s version %d (was %d): a branch must not move the investigation", ev, st, ver, versionBefore)
	}
	if n := jobs(t, pool, stages.JobTrial) + jobs(t, pool, stages.JobCounterfactual) + jobs(t, pool, stages.JobBranch); n != 0 {
		t.Errorf("%d jobs queued after the branch", n)
	}
}

// A commit branch replays the other commit and compares against the incident's signature on
// that commit, so the same failure there is SAME_FAILURE.
func TestBranchCommitSameFailure(t *testing.T) {
	pool, d, f := branchCase(t)
	expected := expectedSignature(t, pool)
	f.answer = func(commit string, _ replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
		s := expected
		s.CommitSHA = commit
		return replayengine.ScenarioOutcome{Signature: s}, nil
	}
	c0 := demoSHAs(t)["c0"]
	create(t, pool, branch.Request{Kind: branch.KindCommit, Label: "the first commit", CommitSHA: c0})
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].commit != c0 {
		t.Fatalf("calls %+v", f.calls)
	}
	got := only(t, pool)
	if got.Status != branch.Completed || got.Result == nil || got.Result.Comparison != branch.SameFailure || got.Result.CommitSHA != c0 {
		t.Fatalf("branch %+v result %+v", got, got.Result)
	}
}

// An incomplete scenario is NOT_RUN, never a claim about the failure.
func TestBranchIncompleteScenarioIsNotRun(t *testing.T) {
	pool, d, f := branchCase(t)
	expected := expectedSignature(t, pool)
	f.answer = func(commit string, _ replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
		return replayengine.ScenarioOutcome{Signature: expected, Incomplete: "step pay: variable payment_id was not saved"}, nil
	}
	create(t, pool, branch.Request{Kind: branch.KindRequestOverride, Label: "x", RequestOverride: json.RawMessage(`{"path":"/api/payments"}`)})
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	got := only(t, pool)
	if got.Status != branch.Completed || got.Result.Comparison != branch.NotRun || !strings.Contains(got.Result.Reason, "variable payment_id") {
		t.Fatalf("branch %+v result %+v", got, got.Result)
	}
}

// A commit the repository does not have is INCOMPATIBLE and starts no sandbox.
func TestBranchUnknownCommitIsIncompatible(t *testing.T) {
	pool, d, f := branchCase(t)
	f.answer = gone
	create(t, pool, branch.Request{Kind: branch.KindCommit, Label: "nowhere", CommitSHA: strings.Repeat("a", 40)})
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("a sandbox was started for an unknown commit: %+v", f.calls)
	}
	got := only(t, pool)
	if got.Status != branch.Incompatible || got.Result == nil || got.Result.Comparison != branch.NotRun || !strings.Contains(got.Result.Reason, "not in the repository") {
		t.Fatalf("branch %+v result %+v", got, got.Result)
	}
	var runs int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM sandbox_runs WHERE run_type = 'BRANCH'`).Scan(&runs)
	if runs != 0 {
		t.Fatalf("%d branch runs stored", runs)
	}
}

// A branch is never worth the investigation: an infrastructure error is retried, and when the
// retries are spent the branch fails and the investigation carries on.
func TestBranchFailureNeverFailsTheInvestigation(t *testing.T) {
	pool, d, f := branchCase(t)
	f.answer = func(string, replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
		return replayengine.ScenarioOutcome{}, errors.New("docker: daemon unavailable")
	}
	b := create(t, pool, branch.Request{Kind: branch.KindRequestOverride, Label: "x", RequestOverride: json.RawMessage(`{"path":"/api/payments"}`)})
	ctx := context.Background()
	for attempt := 1; attempt <= 3; attempt++ {
		if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at = now() WHERE job_type = 'branch'`); err != nil {
			t.Fatal(err)
		}
		err := runOne(t, pool, d)
		if attempt < 3 {
			if err == nil {
				t.Fatalf("attempt %d: want the error so the job is retried", attempt)
			}
			if got := only(t, pool); got.Status != branch.Queued {
				t.Fatalf("attempt %d: branch is %s while retries remain", attempt, got.Status)
			}
		} else if err != nil {
			t.Fatalf("last attempt: %v (the branch must record its own failure and settle the job)", err)
		}
	}
	got := only(t, pool)
	if got.ID != b.ID || got.Status != branch.Failed || got.Result == nil || got.Result.Comparison != branch.NotRun || !strings.Contains(got.Result.Reason, "daemon unavailable") {
		t.Fatalf("branch %+v result %+v", got, got.Result)
	}
	var jobStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM jobs WHERE job_type = 'branch'`).Scan(&jobStatus)
	if st, _ := status(t, pool); st != "ANALYZING" || jobStatus != "COMPLETED" || len(f.calls) != 3 {
		t.Fatalf("investigation %s, job %s, replays %d", st, jobStatus, len(f.calls))
	}
}

// A cancelled investigation starts no sandbox.
func TestBranchOnACancelledInvestigationIsNotRun(t *testing.T) {
	pool, d, f := branchCase(t)
	f.answer = gone
	create(t, pool, branch.Request{Kind: branch.KindRequestOverride, Label: "x", RequestOverride: json.RawMessage(`{"path":"/api/payments"}`)})
	if _, err := pool.Exec(context.Background(), `UPDATE investigations SET status = 'CANCELLED' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	got := only(t, pool)
	if len(f.calls) != 0 || got.Status != branch.Failed || !strings.Contains(got.Result.Reason, "cancelled") {
		t.Fatalf("replays %d, branch %+v result %+v", len(f.calls), got, got.Result)
	}
}
