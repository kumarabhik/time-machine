package reprotrial_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/worker"
)

var expected = replay.Signature{
	CommitSHA: strings.Repeat("c", 40), OutcomeClass: replay.OutcomeHTTP500Recovered, ErrorType: "runtime.Error: integer divide by zero",
	AppFrames: []string{"payment.CalculateInstallment"}, Location: replay.Location{File: "payment/installment.go", Line: 12}, Operation: "POST /api/payments",
}

// fake answers each run number from its own script (one answer per attempt) and records the run
// IDs it was given.
type fake struct {
	mu      sync.Mutex
	runIDs  []string
	answers map[int][]func() (reprotrial.Observation, error)
	calls   map[int]int
}

func (f *fake) Replay(_ context.Context, _ project.Registration, m manifest.Manifest, l *queue.Lease, runID string) (reprotrial.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runIDs = append(f.runIDs, runID)
	if m.Source.CommitSHA != expected.CommitSHA {
		return reprotrial.Observation{}, errors.New("the runner was not given the stored manifest")
	}
	var p struct {
		RunNo int `json:"run_no"`
	}
	if err := json.Unmarshal(l.Payload, &p); err != nil {
		return reprotrial.Observation{}, err
	}
	if f.calls == nil {
		f.calls = map[int]int{}
	}
	i := f.calls[p.RunNo]
	f.calls[p.RunNo]++
	return f.answers[p.RunNo][i]()
}

// script gives each run number one answer, in order of the runs.
func script(answers ...func() (reprotrial.Observation, error)) map[int][]func() (reprotrial.Observation, error) {
	out := map[int][]func() (reprotrial.Observation, error){}
	for i, a := range answers {
		out[i+1] = []func() (reprotrial.Observation, error){a}
	}
	return out
}

func matched() (reprotrial.Observation, error) {
	return reprotrial.Observation{Signature: expected, Duration: 7 * time.Second}, nil
}

func gone() (reprotrial.Observation, error) {
	return reprotrial.Observation{Signature: replay.Signature{CommitSHA: expected.CommitSHA, OutcomeClass: "HTTP_201", Operation: expected.Operation}}, nil
}

func infra() (reprotrial.Observation, error) {
	return reprotrial.Observation{}, errors.New("docker: daemon unavailable")
}

// runnerCase is a trial ready to run, with a manifest the runner can read.
func runnerCase(t *testing.T, runs int) (*pgxpool.Pool, *reprotrial.Service, reprotrial.Trial) {
	t.Helper()
	m := manifest.Manifest{Source: manifest.Source{CommitSHA: expected.CommitSHA}, ExpectedFailure: manifest.ExpectedFailure{StrictSignature: expected}}
	b, _ := json.Marshal(m)
	pool := seedWith(t, "INCONCLUSIVE", "MISMATCHED", true, string(b))
	svc := &reprotrial.Service{Pool: pool}
	tr, err := svc.Start(context.Background(), "prj_1", "inv_1", "usr_1", runs)
	if err != nil {
		t.Fatal(err)
	}
	return pool, svc, tr
}

func newWorker(pool *pgxpool.Pool, f *fake) *worker.Worker {
	r := &reprotrial.Runner{Pool: pool, Regs: []project.Registration{{Service: "s"}}, Replayer: f}
	return &worker.Worker{Queue: &queue.Queue{Pool: pool}, ID: "w1", Lease: 10 * time.Second, Backoff: time.Millisecond,
		Handlers: map[string]worker.Handler{queue.JobReproTrial: r.Handle}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func drain(t *testing.T, pool *pgxpool.Pool, w *worker.Worker) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if _, err := pool.Exec(context.Background(), `UPDATE jobs SET next_run_at = now() WHERE status = 'QUEUED'`); err != nil {
			t.Fatal(err)
		}
		did, _ := w.RunOnce(context.Background())
		if !did {
			return
		}
	}
	t.Fatal("jobs never drained")
}

func only(t *testing.T, svc *reprotrial.Service) reprotrial.Trial {
	t.Helper()
	items, err := svc.List(context.Background(), "prj_1", "inv_1")
	if err != nil || len(items) != 1 {
		t.Fatalf("items %+v err %v", items, err)
	}
	return items[0]
}

var trialRun = regexp.MustCompile(`^job_[0-9a-f]{16}_rt$`)

// Five runs, three reproduce: INTERMITTENT, 3 of 5, recorded once in the ledger and the event
// stream, and the investigation is untouched.
func TestRunnerIntermittent(t *testing.T) {
	pool, svc, tr := runnerCase(t, 5)
	f := &fake{answers: script(matched, gone, matched, gone, matched)}
	drain(t, pool, newWorker(pool, f))

	got := only(t, svc)
	if got.ID != tr.ID || got.Status != reprotrial.StatusCompleted || got.Summary == nil || got.CompletedAt == nil {
		t.Fatalf("trial %+v", got)
	}
	s := got.Summary
	if s.Classification != reprotrial.Intermittent || s.Rate.Reproduced != 3 || s.Rate.Observed != 5 || !strings.Contains(s.Statement, "Reproduced 3 of 5 runs") {
		t.Fatalf("summary %+v rate %+v", s, s.Rate)
	}
	statuses := map[reprotrial.RunStatus]int{}
	for _, r := range got.Runs {
		statuses[r.Status]++
		if r.Status == reprotrial.Matched && (r.DurationMS != 7000 || !strings.HasPrefix(r.SignatureHash, "sha256:") || r.OutcomeClass != replay.OutcomeHTTP500Recovered) {
			t.Errorf("run %+v", r)
		}
	}
	if statuses[reprotrial.Matched] != 3 || statuses[reprotrial.Mismatched] != 2 {
		t.Fatalf("runs %+v", got.Runs)
	}
	for _, id := range f.runIDs {
		if !trialRun.MatchString(id) {
			t.Errorf("run ID %q: it must derive from the job so cleanup and the reaper find it", id)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM evidence_ledger WHERE source = 'reproduction_trial ' || $1 AND result = 'INFO'`, tr.ID); n != 1 {
		t.Errorf("ledger entries = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM investigation_events WHERE payload->>'run_type' = 'REPRODUCTION_TRIAL'
		AND payload->>'trial_id' = $1 AND payload->>'classification' = 'INTERMITTENT'`, tr.ID); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
	var st, repro string
	var version int
	_ = pool.QueryRow(context.Background(), `SELECT status, reproduction_status, version FROM investigations WHERE id = 'inv_1'`).Scan(&st, &repro, &version)
	if st != "INCONCLUSIVE" || repro != "MISMATCHED" || version != 1 {
		t.Fatalf("the trial moved the investigation: %s %s v%d", st, repro, version)
	}
	// No run is stored as a sandbox run: they are not one of the trial's timelines or attempt measures.
	if n := count(t, pool, `SELECT count(*) FROM sandbox_runs`); n != 0 {
		t.Errorf("sandbox_runs = %d", n)
	}
}

// An incomplete scenario is AMBIGUOUS, never a reproduction.
func TestRunnerIncompleteIsAmbiguous(t *testing.T) {
	pool, svc, _ := runnerCase(t, 2)
	f := &fake{answers: script(
		func() (reprotrial.Observation, error) {
			return reprotrial.Observation{Signature: expected, Incomplete: "step pay: variable payment_id was not saved"}, nil
		},
		matched,
	)}
	drain(t, pool, newWorker(pool, f))
	got := only(t, svc)
	if got.Summary.Rate.Reproduced != 1 || got.Summary.Rate.Observed != 2 || !strings.Contains(got.Summary.Statement, "ambiguous") {
		t.Fatalf("summary %+v", got.Summary)
	}
}

// An infrastructure error is retried; when a run's attempts are spent it is ERROR, left out of n,
// and the investigation carries on.
func TestRunnerInfrastructureErrorsAreRetriedThenLeftOut(t *testing.T) {
	pool, svc, _ := runnerCase(t, 2)
	// run 1: three failed attempts (its job allows 3); run 2: one failure, then a match.
	f := &fake{answers: map[int][]func() (reprotrial.Observation, error){1: {infra, infra, infra}, 2: {infra, matched}}}
	drain(t, pool, newWorker(pool, f))
	got := only(t, svc)
	if got.Status != reprotrial.StatusCompleted || got.Summary.Errors != 1 || got.Summary.Rate == nil || got.Summary.Rate.Observed != 1 || got.Summary.Rate.Reproduced != 1 {
		t.Fatalf("trial %+v summary %+v", got, got.Summary)
	}
	var errored int
	for _, r := range got.Runs {
		if r.Status == reprotrial.Errored {
			errored++
			if !strings.Contains(r.Reason, "daemon unavailable") {
				t.Errorf("reason %q", r.Reason)
			}
		}
	}
	var st string
	_ = pool.QueryRow(context.Background(), `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&st)
	// The run job itself recorded the ERROR and closed the trial (not only the derived view).
	if n := count(t, pool, `SELECT count(*) FROM reproduction_trial_runs WHERE status = 'ERROR'`); n != 1 {
		t.Errorf("stored ERROR runs = %d, want 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM reproduction_trials WHERE status = 'COMPLETED'`); n != 1 {
		t.Errorf("stored completed trials = %d, want 1", n)
	}
	if errored != 1 || st != "INCONCLUSIVE" || len(f.runIDs) != 5 {
		t.Fatalf("errored %d, investigation %s, replays %d", errored, st, len(f.runIDs))
	}
}

// A scenario the engine refuses cannot get better by retrying: the run is ERROR at once.
func TestRunnerScenarioErrorIsNotRetried(t *testing.T) {
	pool, svc, _ := runnerCase(t, 2)
	bad := func() (reprotrial.Observation, error) {
		return reprotrial.Observation{}, replayengine.ErrScenario
	}
	f := &fake{answers: script(bad, bad)}
	drain(t, pool, newWorker(pool, f))
	if got := only(t, svc); got.Summary == nil || got.Summary.Classification != reprotrial.Undetermined || len(f.runIDs) != 2 {
		t.Fatalf("trial %+v, replays %d", got, len(f.runIDs))
	}
}

// A cancelled investigation starts no sandbox; its runs settle as ERROR.
func TestRunnerCancelledInvestigation(t *testing.T) {
	pool, svc, _ := runnerCase(t, 2)
	if _, err := pool.Exec(context.Background(), `UPDATE investigations SET status = 'CANCELLED' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	drain(t, pool, newWorker(pool, f))
	got := only(t, svc)
	if len(f.runIDs) != 0 || got.Status != reprotrial.StatusCompleted || got.Summary.Classification != reprotrial.Undetermined || !strings.Contains(got.Runs[0].Reason, "cancelled") {
		t.Fatalf("replays %d, trial %+v", len(f.runIDs), got)
	}
}
