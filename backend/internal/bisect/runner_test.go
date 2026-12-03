package bisect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/worker"
)

// fakeReplayer answers per commit; it never starts a sandbox. behave gets the commit and how many
// times that commit was replayed before.
type fakeReplayer struct {
	mu     sync.Mutex
	calls  []string
	behave func(commit string, n int) (Observation, error)
}

func (f *fakeReplayer) Replay(_ context.Context, _ project.Registration, m manifest.Manifest, l *queue.Lease, commit, runID string) (Observation, error) {
	f.mu.Lock()
	n := 0
	for _, c := range f.calls {
		if c == commit {
			n++
		}
	}
	f.calls = append(f.calls, commit)
	f.mu.Unlock()
	if !strings.HasPrefix(runID, l.JobID+"_r") || m.Source.CommitSHA == "" {
		return Observation{}, fmt.Errorf("run id %q of job %s", runID, l.JobID)
	}
	return f.behave(commit, n)
}

func (f *fakeReplayer) replayed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// failsFrom makes every commit at index >= first fail as the incident and the others pass.
func failsFrom(commits []string, first int) func(string, int) (Observation, error) {
	return func(commit string, _ int) (Observation, error) {
		if slices.Index(commits, commit) >= first {
			return failing(commit), nil
		}
		return passing(commit), nil
	}
}

func failing(commit string) Observation {
	s := expected(commit)
	return Observation{Signature: s}
}

func passing(commit string) Observation {
	return Observation{Signature: replay.Signature{CommitSHA: commit, OutcomeClass: "HTTP_422", Operation: "POST /api/payments"}}
}

// start seeds inv_1 on commits[len-1], starts a bisect from commits[0] and returns the runner.
func (f *fixture) start(t *testing.T, commits []string, repeats int, fake *fakeReplayer) *Runner {
	t.Helper()
	f.seed(t, commits[len(commits)-1], commits[len(commits)-2], seedOpts{})
	if _, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1",
		RequestedBy: "usr_1", GoodCommit: commits[0], Repeats: repeats}); err != nil {
		t.Fatal(err)
	}
	return &Runner{Pool: f.pool, RepoRoot: f.root, Regs: f.regs, Replayer: fake}
}

// drain runs bisect jobs until none is left; it returns how many ran.
func (f *fixture) drain(t *testing.T, r *Runner) int {
	t.Helper()
	w := &worker.Worker{Queue: &queue.Queue{Pool: f.pool}, ID: "w1", Lease: 10 * time.Second, Backoff: time.Millisecond,
		Handlers: map[string]worker.Handler{JobBisect: r.Handle}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	n := 0
	for ; n < 64; n++ {
		did, err := w.RunOnce(context.Background())
		if err != nil && !errors.Is(err, errInfraForTest) {
			t.Fatalf("job %d: %v", n, err)
		}
		if !did {
			time.Sleep(20 * time.Millisecond) // a retried job waits out its backoff
			if did, _ = w.RunOnce(context.Background()); !did {
				return n
			}
		}
	}
	t.Fatal("bisect did not finish in 64 jobs")
	return n
}

var errInfraForTest = errors.New("docker daemon unavailable (test)")

func (f *fixture) view(t *testing.T) View {
	t.Helper()
	v, err := f.service().Get(context.Background(), "prj_1", "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func outcomesOf(v View) []string {
	var out []string
	for _, s := range v.Steps {
		out = append(out, fmt.Sprintf("%d:%s", s.Position, s.Outcome))
	}
	return out
}

func TestRunnerFindsTheFirstFailingCommit(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(5)
	fake := &fakeReplayer{behave: failsFrom(c, 2)}
	r := f.start(t, c, 2, fake)
	jobs := f.drain(t, r)

	v := f.view(t)
	if v.Status != StatusFound || v.LastGood != c[1] || v.FirstBad != c[2] || len(v.Candidates) != 0 || v.CompletedAt == nil {
		t.Fatalf("%+v", v)
	}
	if got, want := outcomesOf(v), []string{"0:PASS", "2:FAIL", "1:PASS"}; !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if jobs != 3 || len(fake.replayed()) != 6 {
		t.Fatalf("%d jobs, %d replays (want 3 and 2 per tested commit)", jobs, len(fake.replayed()))
	}
	for _, s := range v.Steps {
		if len(s.Runs) != 2 || !strings.HasPrefix(s.EvidenceHash, "sha256:") || s.Reason == "" || s.Commit != c[s.Position] {
			t.Fatalf("step %+v", s)
		}
		for _, run := range s.Runs {
			if !strings.HasPrefix(run.SignatureHash, "sha256:") || run.OutcomeClass == "" || run.ReproductionStatus == "" {
				t.Fatalf("run %+v", run)
			}
		}
	}
	if !strings.HasPrefix(v.EvidenceHash, "sha256:") {
		t.Fatalf("evidence %q", v.EvidenceHash)
	}
	if n := f.count(t, `SELECT count(*) FROM evidence_ledger WHERE investigation_id = 'inv_1' AND source = 'bisect' AND result = 'INFO'`); n != 1 {
		t.Fatalf("%d ledger entries", n)
	}
	// The bisect entry joins the hash chain (P2-28).
	if cv, err := ledger.Verify(context.Background(), f.pool, nil, "prj_1", "inv_1"); err != nil || cv.Status != ledger.StatusValid || cv.Legacy != 0 || cv.Chained < 1 {
		t.Fatalf("the bisect entry does not chain: %+v, %v", cv, err)
	}
	if n := f.count(t, `SELECT count(*) FROM investigation_events WHERE investigation_id = 'inv_1' AND payload->>'run_type' = 'BISECT' AND payload->>'status' = 'FOUND'`); n != 1 {
		t.Fatalf("%d events", n)
	}
	if n := f.count(t, `SELECT count(*) FROM investigations WHERE id = 'inv_1' AND status = 'COMPLETED' AND version = 1`); n != 1 {
		t.Fatal("the investigation changed")
	}
}

// A commit that does not build is INCOMPATIBLE and one whose repeats disagree is FLAKY; both are
// skipped, and when a skip sits inside the boundary the answer stays open, naming every candidate.
func TestRunnerSkipsAndStaysOpen(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(6)
	truth := failsFrom(c, 3)
	fake := &fakeReplayer{behave: func(commit string, n int) (Observation, error) {
		switch commit {
		case c[2]:
			return Observation{}, &sandbox.BuildError{Output: "app.go:1: syntax error"}
		case c[3]:
			if n%2 == 0 {
				return passing(commit), nil
			}
			return failing(commit), nil
		}
		return truth(commit, n)
	}}
	r := f.start(t, c, 2, fake)
	f.drain(t, r)
	v := f.view(t)
	if got, want := outcomesOf(v), []string{"0:PASS", "2:INCOMPATIBLE", "1:PASS", "3:FLAKY", "4:FAIL"}; !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if v.Status != StatusInconclusive || !slices.Equal(v.Candidates, c[2:5]) || v.FirstBad != "" || v.Reason == "" {
		t.Fatalf("%+v", v)
	}
	if !strings.Contains(v.Steps[1].Reason, "syntax error") {
		t.Fatalf("build reason %q", v.Steps[1].Reason)
	}
}

// A commit whose migrations differ from the incident's is INCOMPATIBLE without being replayed.
func TestRunnerDoesNotRunACommitWithOtherMigrations(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(2)
	added := f.h.commit(map[string]string{"migrations/002.sql": "ALTER TABLE t ADD c int;"})
	f.h.git("rm", "--quiet", "migrations/002.sql")
	removed := f.h.commit(map[string]string{"app.go": "back"})
	commits := []string{c[0], c[1], added, removed}
	fake := &fakeReplayer{behave: failsFrom(commits, 3)}
	r := f.start(t, commits, 1, fake)
	f.drain(t, r)
	v := f.view(t)
	if slices.Contains(fake.replayed(), added) {
		t.Fatal("the commit with other migrations was replayed")
	}
	if got, want := outcomesOf(v), []string{"0:PASS", "1:PASS", "2:INCOMPATIBLE"}; !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if v.Status != StatusInconclusive || !slices.Equal(v.Candidates, commits[2:]) || len(v.Steps[2].Runs) != 0 {
		t.Fatalf("%+v", v)
	}
}

// A different failure is not the incident: OTHER_FAILURE, skipped.
func TestRunnerOtherFailureIsSkipped(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	fake := &fakeReplayer{behave: func(commit string, n int) (Observation, error) {
		if commit == c[1] {
			s := expected(commit)
			s.ErrorType, s.AppFrames = "runtime.Error: nil pointer dereference", []string{"payment.(*Service).Create"}
			return Observation{Signature: s}, nil
		}
		return passing(commit), nil
	}}
	r := f.start(t, c, 1, fake)
	f.drain(t, r)
	v := f.view(t)
	if got := outcomesOf(v); !slices.Equal(got, []string{"0:PASS", "1:OTHER_FAILURE"}) || v.Status != StatusInconclusive {
		t.Fatalf("%v %+v", got, v)
	}
}

// The good commit is replayed, never assumed: failing there leaves no boundary.
func TestRunnerGoodCommitThatFails(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(4)
	fake := &fakeReplayer{behave: failsFrom(c, 0)}
	r := f.start(t, c, 1, fake)
	f.drain(t, r)
	v := f.view(t)
	if v.Status != StatusInconclusive || len(v.Steps) != 1 || v.Steps[0].Outcome != Fail || len(v.Candidates) != 0 ||
		!strings.Contains(v.Reason, "good commit does not pass") {
		t.Fatalf("%+v", v)
	}
}

// An incomplete replay cannot be judged: OTHER_FAILURE, never PASS.
func TestRunnerIncompleteReplayIsNotAPass(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	fake := &fakeReplayer{behave: func(commit string, n int) (Observation, error) {
		o := passing(commit)
		if commit == c[1] {
			o.Incomplete = "step 2 did not run"
		}
		return o, nil
	}}
	r := f.start(t, c, 1, fake)
	f.drain(t, r)
	v := f.view(t)
	if got := outcomesOf(v); !slices.Equal(got, []string{"0:PASS", "1:OTHER_FAILURE"}) || !strings.Contains(v.Steps[1].Reason, "incomplete") {
		t.Fatalf("%v %+v", got, v.Steps)
	}
}

// Infrastructure errors are retried; the last attempt records the bisect FAILED (with a ledger
// entry) instead of leaving it RUNNING forever, and the investigation is untouched.
func TestRunnerInfrastructureFailure(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	fake := &fakeReplayer{behave: func(string, int) (Observation, error) { return Observation{}, errInfraForTest }}
	r := f.start(t, c, 1, fake)
	f.drain(t, r)
	v := f.view(t)
	if v.Status != StatusFailed || len(v.Steps) != 0 || !strings.Contains(v.Reason, "docker daemon unavailable") || v.CompletedAt == nil {
		t.Fatalf("%+v", v)
	}
	if n := len(fake.replayed()); n != 3 {
		t.Fatalf("%d attempts, want 3", n)
	}
	if n := f.count(t, `SELECT count(*) FROM evidence_ledger WHERE source = 'bisect'`); n != 1 {
		t.Fatalf("%d ledger entries", n)
	}
	if n := f.count(t, `SELECT count(*) FROM investigations WHERE id = 'inv_1' AND status = 'COMPLETED'`); n != 1 {
		t.Fatal("the investigation changed")
	}

	// A FAILED bisect may be started again; the new one is the one read back.
	again, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0]})
	if err != nil || again.ID == v.ID || again.Status != StatusRunning {
		t.Fatalf("restart: %+v %v", again, err)
	}
	if got := f.view(t); got.ID != again.ID {
		t.Fatalf("read %s, want the new %s", got.ID, again.ID)
	}
	if _, err := f.service().Start(context.Background(), StartRequest{ProjectID: "prj_1", InvestigationID: "inv_1", RequestedBy: "usr_1", GoodCommit: c[0]}); !errors.Is(err, ErrExists) {
		t.Fatalf("a second running bisect: %v", err)
	}
}

// An error that retrying cannot fix (here: the service is no longer registered) records the bisect
// FAILED on the first attempt, never leaving it RUNNING.
func TestRunnerPermanentFailureEndsTheBisect(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	fake := &fakeReplayer{behave: failsFrom(c, 2)}
	r := f.start(t, c, 1, fake)
	r.Regs = nil
	f.drain(t, r)
	v := f.view(t)
	if v.Status != StatusFailed || !strings.Contains(v.Reason, "no service registration") || len(fake.replayed()) != 0 {
		t.Fatalf("%+v", v)
	}
	if n := f.count(t, `SELECT count(*) FROM jobs WHERE job_type = 'bisect' AND attempts = 1 AND status = 'COMPLETED'`); n != 1 {
		t.Fatalf("want one completed attempt, got %d", n)
	}
}

// A second job for a step already recorded (a duplicate or stale job) writes nothing.
func TestRunnerIgnoresAStaleStepJob(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(4)
	fake := &fakeReplayer{behave: failsFrom(c, 1)}
	r := f.start(t, c, 1, fake)
	f.drain(t, r)
	before := f.view(t)
	if _, err := queue.Enqueue(context.Background(), f.pool, queue.NewJob{InvestigationID: "inv_1", Type: JobBisect,
		Payload: jobPayload{BisectID: before.ID, Step: 1}, IdempotencyKey: "dup"}); err != nil {
		t.Fatal(err)
	}
	calls := len(fake.replayed())
	if n := f.drain(t, r); n != 1 {
		t.Fatalf("%d jobs", n)
	}
	after := f.view(t)
	if len(fake.replayed()) != calls || len(after.Steps) != len(before.Steps) || after.EvidenceHash != before.EvidenceHash {
		t.Fatalf("a stale job changed the bisect: %+v", after)
	}
}

func TestRunnerRefusesABadPayload(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(3)
	fake := &fakeReplayer{behave: failsFrom(c, 2)}
	r := f.start(t, c, 1, fake)
	for i, p := range []any{map[string]any{"bisect_id": "bis_x", "step": 1}, map[string]any{"step": 0}, "x"} {
		l := &queue.Lease{JobID: "job_0000000000000001", InvestigationID: "inv_1", Type: JobBisect, Token: 1}
		b, _ := json.Marshal(p)
		l.Payload = b
		if _, err := r.Handle(context.Background(), l); err == nil {
			t.Fatalf("payload %d accepted", i)
		}
	}
}

func TestRunnerStopsAtTheStepLimit(t *testing.T) {
	f := newFixture(t)
	c := f.h.linear(8)
	fake := &fakeReplayer{behave: failsFrom(c, 6)}
	r := f.start(t, c, 1, fake)
	r.MaxSteps = 2
	f.drain(t, r)
	v := f.view(t)
	if v.Status != StatusInconclusive || len(v.Steps) != 2 || !strings.Contains(v.Reason, "step limit") || !slices.Contains(v.Candidates, c[6]) {
		t.Fatalf("%+v", v)
	}
}
