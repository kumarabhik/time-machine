package bisect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/experiment"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// Observation is what the trusted observers saw in one replay of the pinned scenario.
type Observation struct {
	Signature  replay.Signature
	Incomplete string // why the scenario stopped early; "" when it ran to the end
}

// Replayer replays the investigation's pinned scenario on one commit, in a fresh sandbox and
// database clone. runID belongs to the lease's job, so the sandbox reaper keeps it while the job
// runs. A commit that does not compile returns an error matching sandbox.ErrBuild.
type Replayer interface {
	Replay(ctx context.Context, reg project.Registration, m manifest.Manifest, l *queue.Lease, commit, runID string) (Observation, error)
}

// Runner is the bisect job handler: one job per step.
type Runner struct {
	Pool     *pgxpool.Pool
	RepoRoot string
	Regs     []project.Registration
	Replayer Replayer
	// MaxSteps lowers the step limit (tests); 0 or more than MaxSteps means MaxSteps.
	MaxSteps int
}

const maxReason = 1000

// fatalError marks a step failure that retrying cannot fix: the bisect ends FAILED at once.
type fatalError struct{ error }

func (f fatalError) Unwrap() error { return f.error }

func fatal(err error) error { return fatalError{err} }

type state struct {
	id, investigationID, service string
	status, good, bad            string
	commits                      []string
	repeats, stepCount           int
	assumptions                  []string
	tested                       map[int]Outcome
	digests                      []stepDigest
}

// stepDigest is what the finished result's evidence hash covers for each step.
type stepDigest struct {
	Step         int     `json:"step"`
	Commit       string  `json:"commit"`
	Outcome      Outcome `json:"outcome"`
	EvidenceHash string  `json:"evidence_hash"`
}

func (r *Runner) maxSteps() int {
	if r.MaxSteps <= 0 || r.MaxSteps > MaxSteps {
		return MaxSteps
	}
	return r.MaxSteps
}

// Handle tests the next commit and records it. A job for a step that is already recorded, or for a
// finished bisect, does nothing (a duplicate or stale job). The writes run in the job's completion
// transaction, after the queue's owner, fencing token and lease check.
func (r *Runner) Handle(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	var p jobPayload
	if err := json.Unmarshal(l.Payload, &p); err != nil || p.BisectID == "" || p.Step < 1 || p.Step > MaxSteps {
		return worker.Result{}, worker.Permanent(fmt.Errorf("bisect: bad job payload %s", l.Payload))
	}
	st, err := r.load(ctx, p.BisectID, l.InvestigationID)
	if errors.Is(err, ErrNotFound) {
		return worker.Result{}, worker.Permanent(fmt.Errorf("bisect %s of %s: %w", p.BisectID, l.InvestigationID, err))
	}
	if err != nil {
		return worker.Result{}, err
	}
	if st.status != StatusRunning || st.stepCount != p.Step-1 || len(st.digests) != st.stepCount {
		return worker.Result{}, nil // stale: the bisect finished, or this step is already recorded
	}
	failed := func(err error) worker.Result {
		reason := "infrastructure: " + err.Error()
		return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
			return st.finish(ctx, tx, Decision{Done: true, Status: StatusFailed, Reason: reason})
		}}
	}
	limit := r.maxSteps()
	d, err := Next(len(st.commits), st.tested, st.stepCount, limit)
	if err != nil {
		return failed(err), nil // stored state the search refuses: retrying cannot help
	}
	if d.Done {
		return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error { return st.finish(ctx, tx, d) }}, nil
	}

	step, err := r.test(ctx, l, st, d.Test, p.Step)
	if err != nil {
		var f fatalError
		if errors.As(err, &f) || l.Attempts >= l.MaxAttempts {
			// Retrying cannot help, or this was the last attempt: record the bisect FAILED rather
			// than leave it RUNNING forever. A FAILED bisect may be started again.
			return failed(err), nil
		}
		return worker.Result{}, err
	}
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		return st.record(ctx, tx, l, step, limit)
	}}, nil
}

func (r *Runner) load(ctx context.Context, bisectID, investigationID string) (*state, error) {
	st := &state{id: bisectID, investigationID: investigationID, tested: map[int]Outcome{}}
	var commits, assumptionsJSON []byte
	err := r.Pool.QueryRow(ctx, `SELECT b.status, b.good_commit, b.bad_commit, b.commits, b.repeats, b.step_count, b.assumptions, svc.name
		FROM bisects b JOIN investigations i ON i.id = b.investigation_id JOIN incidents inc ON inc.id = i.incident_id
		JOIN services svc ON svc.id = inc.service_id
		WHERE b.id = $1 AND b.investigation_id = $2`, bisectID, investigationID).Scan(
		&st.status, &st.good, &st.bad, &commits, &st.repeats, &st.stepCount, &assumptionsJSON, &st.service)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(commits, &st.commits); err != nil {
		return nil, fmt.Errorf("bisect: commits: %w", err)
	}
	if err := json.Unmarshal(assumptionsJSON, &st.assumptions); err != nil {
		return nil, fmt.Errorf("bisect: assumptions: %w", err)
	}
	rows, err := r.Pool.Query(ctx, `SELECT step, position, commit_sha, outcome, evidence_hash FROM bisect_steps WHERE bisect_id = $1 ORDER BY step`, bisectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d stepDigest
		var pos int
		if err := rows.Scan(&d.Step, &pos, &d.Commit, &d.Outcome, &d.EvidenceHash); err != nil {
			return nil, err
		}
		st.tested[pos] = d.Outcome
		st.digests = append(st.digests, d)
	}
	return st, rows.Err()
}

func (r *Runner) registration(service string) (project.Registration, error) {
	for _, reg := range r.Regs {
		if reg.Service == service {
			return reg, nil
		}
	}
	return project.Registration{}, fmt.Errorf("bisect: no service registration for %q", service)
}

// test replays the scenario on one commit `repeats` times and classifies it. An error is an
// infrastructure failure (retried); everything about the commit itself is an outcome.
func (r *Runner) test(ctx context.Context, l *queue.Lease, st *state, pos, number int) (Step, error) {
	commit := st.commits[pos]
	step := Step{Number: number, Commit: commit, Position: pos, Runs: []Run{}}
	reg, err := r.registration(st.service)
	if err != nil {
		return Step{}, fatal(err)
	}
	m, err := latestManifest(ctx, r.Pool, st.investigationID)
	if errors.Is(err, errManifest) {
		return Step{}, fatal(err)
	}
	if err != nil {
		return Step{}, err // the database: retried
	}
	if m.Source.CommitSHA != st.bad {
		return Step{}, fatal(fmt.Errorf("bisect: the manifest's commit %s is not the bisect's %s", m.Source.CommitSHA, st.bad))
	}
	repo := filepath.Join(r.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	same, err := SameMigrations(ctx, repo, reg.Database.MigrationsDir, commit, st.bad)
	if err != nil {
		return Step{}, fmt.Errorf("bisect: migrations of %s: %w", commit[:12], err)
	}
	if !same {
		step.Outcome = Incompatible
		step.Reason = fmt.Sprintf("its %s differ from the incident commit's, so the fixture does not apply; not run", reg.Database.MigrationsDir)
		return step.sealed()
	}

	expected := m.ExpectedFailure.StrictSignature
	expected.CommitSHA = commit // only the code changes
	var outcomes []Outcome
	var reasons []string
	for i := 1; i <= st.repeats; i++ {
		obs, err := r.Replayer.Replay(ctx, reg, m, l, commit, fmt.Sprintf("%s_r%d", l.JobID, i))
		var be *sandbox.BuildError
		switch {
		case errors.As(err, &be):
			step.Outcome, step.Reason = Incompatible, "does not build: "+firstLine(be.Output)
			return step.sealed()
		case errors.Is(err, sandbox.ErrBuild):
			step.Outcome, step.Reason = Incompatible, "does not build"
			return step.sealed()
		case err != nil:
			return Step{}, fmt.Errorf("bisect: replay %s run %d: %w", commit[:12], i, err)
		}
		o, reason, run, err := classify(expected, obs)
		if err != nil {
			return Step{}, err
		}
		outcomes, reasons = append(outcomes, o), append(reasons, reason)
		step.Runs = append(step.Runs, run)
	}
	step.Outcome, step.Reason = outcomes[0], reasons[0]
	for _, o := range outcomes[1:] {
		if o != outcomes[0] {
			parts := make([]string, len(outcomes))
			for i, o := range outcomes {
				parts[i] = string(o)
			}
			step.Outcome, step.Reason = Flaky, "the repeats disagree: "+strings.Join(parts, ", ")
			break
		}
	}
	return step.sealed()
}

// classify judges one replay against the incident's strict signature on that commit.
func classify(expected replay.Signature, obs Observation) (Outcome, string, Run, error) {
	sig, err := json.Marshal(obs.Signature)
	if err != nil {
		return "", "", Run{}, fmt.Errorf("bisect: signature: %w", err)
	}
	match := replay.Match(expected, obs.Signature)
	run := Run{OutcomeClass: obs.Signature.OutcomeClass, ReproductionStatus: match.Status, SignatureHash: storage.Digest(sig)}
	if run.OutcomeClass == "" {
		run.OutcomeClass = "NONE"
	}
	if obs.Incomplete != "" {
		return OtherFailure, "the replay is incomplete, so it cannot be judged: " + obs.Incomplete, run, nil
	}
	ev := experiment.Evaluate(expected, obs.Signature, "")
	switch {
	case ev.Supported:
		return Pass, ev.Reason, run, nil
	case match.Status == replay.Matched:
		return Fail, "the incident's strict signature, with only the commit swapped", run, nil
	default:
		reason := ev.Reason
		if len(match.Differences) > 0 {
			reason += " (" + strings.Join(match.Differences, "; ") + ")"
		}
		return OtherFailure, reason, run, nil
	}
}

// sealed sets the step's evidence hash over its commit, outcome and runs.
func (s Step) sealed() (Step, error) {
	h, err := storage.CanonicalDigest(map[string]any{"commit": s.Commit, "outcome": s.Outcome, "runs": s.Runs})
	if err != nil {
		return Step{}, err
	}
	s.EvidenceHash = h
	s.Reason = clip(s.Reason)
	return s, nil
}

// record stores the step, then queues the next step or finishes the bisect.
func (st *state) record(ctx context.Context, tx pgx.Tx, l *queue.Lease, step Step, limit int) error {
	tag, err := tx.Exec(ctx, `UPDATE bisects SET step_count = step_count + 1 WHERE id = $1 AND status = 'RUNNING' AND step_count = $2`,
		st.id, st.stepCount)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("bisect %s moved on: %w", st.id, investigation.ErrConflict)
	}
	runs, err := json.Marshal(step.Runs)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bisect_steps (bisect_id, step, commit_sha, position, outcome, reason, runs, evidence_hash, job_id, fencing_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		st.id, step.Number, step.Commit, step.Position, step.Outcome, step.Reason, runs, step.EvidenceHash, l.JobID, l.Token); err != nil {
		return err
	}
	st.tested = maps.Clone(st.tested)
	st.tested[step.Position] = step.Outcome
	st.digests = append(st.digests, stepDigest{Step: step.Number, Commit: step.Commit, Outcome: step.Outcome, EvidenceHash: step.EvidenceHash})
	st.stepCount++
	d, err := Next(len(st.commits), st.tested, st.stepCount, limit)
	if err != nil {
		return err
	}
	if d.Done {
		return st.finish(ctx, tx, d)
	}
	_, err = queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: st.investigationID, Type: JobBisect,
		Payload: jobPayload{BisectID: st.id, Step: step.Number + 1}, IdempotencyKey: stepKey(st.id, step.Number+1)})
	return err
}

// finish records the result, its evidence hash, a ledger entry and an event. The investigation's
// state, verdict and certificate are not touched.
func (st *state) finish(ctx context.Context, tx pgx.Tx, d Decision) error {
	var lastGood, firstBad string
	candidates := []string{}
	switch d.Status {
	case StatusFound:
		lastGood, firstBad = st.commits[d.LastGood], st.commits[d.FirstBad]
	case StatusInconclusive:
		for _, p := range d.Candidates {
			candidates = append(candidates, st.commits[p])
		}
	}
	reason := clip(d.Reason)
	hash, err := storage.CanonicalDigest(map[string]any{
		"status": d.Status, "good_commit": st.good, "bad_commit": st.bad, "last_good_commit": lastGood,
		"first_bad_commit": firstBad, "candidates": candidates, "reason": reason, "steps": st.digests, "assumptions": st.assumptions,
	})
	if err != nil {
		return err
	}
	candidatesJSON, err := json.Marshal(candidates)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE bisects SET status = $2, last_good_commit = NULLIF($3, ''), first_bad_commit = NULLIF($4, ''),
			candidates = $5, reason = $6, evidence_hash = $7, completed_at = now()
		WHERE id = $1 AND status = 'RUNNING'`, st.id, d.Status, lastGood, firstBad, candidatesJSON, reason, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("bisect %s already finished: %w", st.id, investigation.ErrConflict)
	}
	if _, err := ledger.Append(ctx, tx, st.investigationID, ledger.Entry{
		Source: "bisect", Expected: "the first commit where the incident fails, by replay on " + fmt.Sprint(len(st.commits)) + " first-parent commits",
		Observed: summary(d.Status, lastGood, firstBad, candidates, len(st.digests), reason), Digest: hash, Result: ledger.Info,
	}); err != nil {
		return err
	}
	_, err = investigation.AppendEvent(ctx, tx, st.investigationID, investigation.EventReplayResult, map[string]any{
		"run_type": "BISECT", "bisect_id": st.id, "status": d.Status, "good_commit": st.good, "bad_commit": st.bad,
		"last_good_commit": lastGood, "first_bad_commit": firstBad, "candidates": candidates, "steps": len(st.digests),
		"reason": reason, "evidence_hash": hash,
		"controlled": []string{"scenario", "fixture", "rng_seed", "frozen_time", "mocks"}, "changed": "code",
	}, "FRESH")
	return err
}

func summary(status, lastGood, firstBad string, candidates []string, steps int, reason string) string {
	switch status {
	case StatusFound:
		return fmt.Sprintf("FOUND in %d steps: %s is the first failing commit; %s passes", steps, firstBad[:12], lastGood[:12])
	case StatusInconclusive:
		short := make([]string, len(candidates))
		for i, c := range candidates {
			short[i] = c[:12]
		}
		if len(short) == 0 {
			return fmt.Sprintf("INCONCLUSIVE after %d steps: %s", steps, reason)
		}
		return fmt.Sprintf("INCONCLUSIVE after %d steps: the first failing commit is one of %s; %s", steps, strings.Join(short, ", "), reason)
	default:
		return fmt.Sprintf("%s after %d steps: %s", status, steps, reason)
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func clip(s string) string {
	if len(s) > maxReason {
		return s[:maxReason] + "..."
	}
	return s
}
