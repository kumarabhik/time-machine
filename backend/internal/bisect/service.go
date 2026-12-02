package bisect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// JobBisect runs one bisect step: it tests one commit, records it, then queues the next step or
// finishes the bisect.
const JobBisect = queue.JobBisect

// Repeats per tested commit (contract: 1 to 3, default 2).
const (
	DefaultRepeats = 2
	MaxRepeats     = 3
)

var (
	ErrNotFound         = errors.New("bisect: not found")
	ErrInvalid          = errors.New("bisect: invalid request")
	ErrActive           = errors.New("bisect: the investigation has not finished")
	ErrNotMatched       = errors.New("bisect: the investigation's baseline did not MATCH the incident")
	ErrGoodRequired     = errors.New("bisect: give a good commit (J07 did not observe the previous commit passing)")
	ErrGoodIncompatible = errors.New("bisect: the good commit's migrations differ from the incident commit's, so the fixture does not apply")
	ErrExists           = errors.New("bisect: this investigation already has a bisect")
)

// finished are the investigation states a bisect may start from. A bisect step's final failure
// must never fail the investigation, and the worker only leaves finished investigations alone.
var finished = map[string]bool{"COMPLETED": true, "INCONCLUSIVE": true, "UNRESOLVED": true, "FAILED": true, "CANCELLED": true}

// assumptions are stated with every bisect (§24.1: "disclose uncertainty").
var assumptions = []string{
	"First-parent history only: a merge is tested as one commit; the commits it brought in are not tested one by one.",
	"One regression: every commit after the first failing one is assumed to fail too, as binary search requires.",
	"Only the code changes: the same scenario, fixture, seed, frozen time and mocks run on every commit; a commit whose migrations differ from the incident's is not run (INCOMPATIBLE).",
	"FAIL means the incident's strict signature with only the commit swapped; any other failure is OTHER_FAILURE and skipped.",
	"Each tested commit is replayed on fresh sandboxes and database clones; repeats that disagree make it FLAKY and skipped. A few repeats do not rule out rare flakes.",
	"The incident's commit is FAIL from its MATCHED baseline; the good commit is replayed, never assumed.",
}

// Service starts and reads bisects.
type Service struct {
	Pool     *pgxpool.Pool
	RepoRoot string
	Regs     []project.Registration
}

// StartRequest asks for a bisect. Repeats 0 means DefaultRepeats; GoodCommit "" means the previous
// commit, only when the J07 counterfactual observed it passing.
type StartRequest struct {
	ProjectID       string
	InvestigationID string
	RequestedBy     string
	GoodCommit      string
	Repeats         int
}

// View is a bisect with its steps.
type View struct {
	ID              string
	InvestigationID string
	Status          string
	GoodCommit      string
	BadCommit       string
	RangeSize       int
	Repeats         int
	LastGood        string
	FirstBad        string
	Candidates      []string
	Reason          string
	Steps           []Step
	Assumptions     []string
	EvidenceHash    string
	CreatedAt       time.Time
	CompletedAt     *time.Time
}

// Step is one tested commit.
type Step struct {
	Number       int
	Commit       string
	Position     int
	Outcome      Outcome
	Reason       string
	Runs         []Run
	EvidenceHash string
	CreatedAt    time.Time
}

// Run is one replay of a tested commit, as the trusted observers saw it.
type Run struct {
	OutcomeClass       string `json:"outcome_class"`
	ReproductionStatus string `json:"reproduction_status"`
	SignatureHash      string `json:"signature_hash"`
}

type jobPayload struct {
	BisectID string `json:"bisect_id"`
	Step     int    `json:"step"`
}

func (s *Service) registration(service string) (project.Registration, error) {
	for _, r := range s.Regs {
		if r.Service == service {
			return r, nil
		}
	}
	return project.Registration{}, fmt.Errorf("bisect: no service registration for %q", service)
}

// Start checks the request, computes the range and queues the first step, in one transaction with
// the bisect row. Nothing is written when it refuses.
func (s *Service) Start(ctx context.Context, r StartRequest) (View, error) {
	if r.Repeats == 0 {
		r.Repeats = DefaultRepeats
	}
	if r.Repeats < 1 || r.Repeats > MaxRepeats {
		return View{}, fmt.Errorf("%w: repeats %d, want 1 to %d", ErrInvalid, r.Repeats, MaxRepeats)
	}
	if r.GoodCommit != "" && !shaRe.MatchString(r.GoodCommit) {
		return View{}, ErrBadCommit
	}

	var status, repro, service string
	err := s.Pool.QueryRow(ctx, `SELECT i.status, i.reproduction_status, svc.name
		FROM investigations i JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		WHERE i.id = $1 AND inc.project_id = $2`, r.InvestigationID, r.ProjectID).Scan(&status, &repro, &service)
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrNotFound
	}
	if err != nil {
		return View{}, err
	}
	if !finished[status] {
		return View{}, fmt.Errorf("%w (%s)", ErrActive, status)
	}
	if repro != "MATCHED" {
		return View{}, fmt.Errorf("%w (%s)", ErrNotMatched, repro)
	}
	m, err := latestManifest(ctx, s.Pool, r.InvestigationID)
	if err != nil {
		return View{}, err
	}
	bad := m.Source.CommitSHA
	good := r.GoodCommit
	if good == "" {
		if good, err = s.j07Good(ctx, r.InvestigationID, m.Source.PreviousCommitSHA); err != nil {
			return View{}, err
		}
	}
	reg, err := s.registration(service)
	if err != nil {
		return View{}, err
	}
	repo := filepath.Join(s.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	commits, err := Range(ctx, repo, good, bad)
	if err != nil {
		return View{}, err
	}
	same, err := SameMigrations(ctx, repo, reg.Database.MigrationsDir, good, bad)
	if err != nil {
		return View{}, err
	}
	if !same {
		return View{}, ErrGoodIncompatible
	}

	commitsJSON, err := json.Marshal(commits)
	if err != nil {
		return View{}, err
	}
	assumptionsJSON, err := json.Marshal(assumptions)
	if err != nil {
		return View{}, err
	}
	id := storage.NewID("bis")
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO bisects (id, investigation_id, requested_by, status, good_commit, bad_commit, commits, repeats, assumptions)
			VALUES ($1, $2, $3, 'RUNNING', $4, $5, $6, $7, $8) ON CONFLICT (investigation_id) WHERE status <> 'FAILED' DO NOTHING`,
			id, r.InvestigationID, r.RequestedBy, good, bad, commitsJSON, r.Repeats, assumptionsJSON)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrExists
		}
		_, err = queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: r.InvestigationID, Type: JobBisect,
			Payload: jobPayload{BisectID: id, Step: 1}, IdempotencyKey: stepKey(id, 1)})
		return err
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, r.ProjectID, r.InvestigationID)
}

func stepKey(id string, step int) string { return fmt.Sprintf("%s:%s:%d", JobBisect, id, step) }

// j07Good is the previous commit when the J07 counterfactual observed it passing.
func (s *Service) j07Good(ctx context.Context, investigationID, prev string) (string, error) {
	if prev == "" {
		return "", ErrGoodRequired
	}
	var passed bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigation_events WHERE investigation_id = $1
		AND payload->>'run_type' = 'PREVIOUS_COMMIT' AND payload->>'result' = 'PREVIOUS_COMMIT_PASSES' AND payload->>'commit' = $2)`,
		investigationID, prev).Scan(&passed); err != nil {
		return "", err
	}
	if !passed {
		return "", ErrGoodRequired
	}
	return prev, nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// errManifest wraps every manifest problem that retrying cannot fix (missing, unreadable, no commit).
var errManifest = errors.New("bisect: unusable manifest")

func latestManifest(ctx context.Context, db querier, investigationID string) (manifest.Manifest, error) {
	var content []byte
	err := db.QueryRow(ctx, `SELECT content FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, investigationID).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return manifest.Manifest{}, fmt.Errorf("%w: %w (no manifest)", errManifest, ErrNotMatched)
	}
	if err != nil {
		return manifest.Manifest{}, err
	}
	var m manifest.Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return manifest.Manifest{}, fmt.Errorf("%w: %w", errManifest, err)
	}
	if !shaRe.MatchString(m.Source.CommitSHA) {
		return manifest.Manifest{}, fmt.Errorf("%w: commit %q: %w", errManifest, m.Source.CommitSHA, ErrBadCommit)
	}
	return m, nil
}

// Get returns the investigation's newest bisect, or ErrNotFound (also for another project's).
func (s *Service) Get(ctx context.Context, projectID, investigationID string) (View, error) {
	var v View
	var commits, candidates, assumptionsJSON []byte
	var lastGood, firstBad, reason, evidence *string
	err := s.Pool.QueryRow(ctx, `SELECT b.id, b.investigation_id, b.status, b.good_commit, b.bad_commit, b.commits, b.repeats,
			b.last_good_commit, b.first_bad_commit, b.candidates, b.reason, b.assumptions, b.evidence_hash, b.created_at, b.completed_at
		FROM bisects b JOIN investigations i ON i.id = b.investigation_id JOIN incidents inc ON inc.id = i.incident_id
		WHERE b.investigation_id = $1 AND inc.project_id = $2
		ORDER BY b.created_at DESC, b.id DESC LIMIT 1`, investigationID, projectID).Scan(
		&v.ID, &v.InvestigationID, &v.Status, &v.GoodCommit, &v.BadCommit, &commits, &v.Repeats,
		&lastGood, &firstBad, &candidates, &reason, &assumptionsJSON, &evidence, &v.CreatedAt, &v.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrNotFound
	}
	if err != nil {
		return View{}, err
	}
	var list []string
	if err := json.Unmarshal(commits, &list); err != nil {
		return View{}, fmt.Errorf("bisect: commits: %w", err)
	}
	v.RangeSize = len(list)
	if err := json.Unmarshal(candidates, &v.Candidates); err != nil {
		return View{}, fmt.Errorf("bisect: candidates: %w", err)
	}
	if err := json.Unmarshal(assumptionsJSON, &v.Assumptions); err != nil {
		return View{}, fmt.Errorf("bisect: assumptions: %w", err)
	}
	v.LastGood, v.FirstBad, v.Reason, v.EvidenceHash = deref(lastGood), deref(firstBad), deref(reason), deref(evidence)
	if v.Steps, err = steps(ctx, s.Pool, v.ID); err != nil {
		return View{}, err
	}
	return v, nil
}

func steps(ctx context.Context, pool *pgxpool.Pool, bisectID string) ([]Step, error) {
	rows, err := pool.Query(ctx, `SELECT step, commit_sha, position, outcome, reason, runs, evidence_hash, created_at
		FROM bisect_steps WHERE bisect_id = $1 ORDER BY step`, bisectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		var st Step
		var runs []byte
		if err := rows.Scan(&st.Number, &st.Commit, &st.Position, &st.Outcome, &st.Reason, &runs, &st.EvidenceHash, &st.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(runs, &st.Runs); err != nil {
			return nil, fmt.Errorf("bisect: runs of step %d: %w", st.Number, err)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
