package trial

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

// Job is the job type of every trial stage. It equals stages.JobTrial; trial cannot import
// stages, which registers this handler.
const Job = "trial"

// The stages of one attempt; the stage of a job is its StageID. A job with no StageID starts
// attempt 1 at defense.
const (
	StageDefense   = "defense"
	StageProsecute = "prosecute"
	StageVerify    = "verify"
)

// Agents is the agent service (*agentclient.Client).
type Agents interface {
	Do(ctx context.Context, call agentclient.Call) (agentclient.Response, error)
}

// AgentConfig is how the trial calls the agent service.
type AgentConfig struct {
	LLMMode        string            // live | replay
	Modes          map[string]string // role -> live | replay; a role without an entry uses LLMMode (DEC-062)
	Model          agentkey.Model
	PromptVersions map[string]string // role -> prompt version
	PolicyVersion  string
	Deadline       time.Duration
}

// modeFor is the LLM mode a call for role sends.
func (a AgentConfig) modeFor(role string) string {
	if m, ok := a.Modes[role]; ok {
		return m
	}
	return a.LLMMode
}

// RunRequest asks the case runner (J03) to execute cases against one candidate.
type RunRequest struct {
	Lease    *queue.Lease
	Reg      project.Registration
	Manifest manifest.Manifest
	Commit   string
	Overlay  map[string][]byte // the patch applier's output
	Cases    []judge.Case      // the original failing scenario, the protected suite, the accepted Prosecutor cases, the holdouts
}

// CaseRunner executes every case three times, each on a fresh database clone, and returns what
// the trusted observers saw (J03). Infrastructure errors (sandbox.ErrInfra, inspector.ErrInspect,
// inspector.ErrIncomparable) are returned as errors, never as a verdict; sandbox.ErrAdmission is a
// budget stop.
type CaseRunner interface {
	Run(ctx context.Context, req RunRequest) ([]judge.Run, error)
}

// SeedReporter is a case runner that can say which seed orders repeat 3 of an investigation
// (design §35.2 rule 3), so the certificate records it (J10). A runner without it gets a repeat
// policy that names no seed.
type SeedReporter interface {
	ShuffleSeed(investigationID string) uint64
}

// RunReport says how a case runner ran an attempt's cases (design §35.2 rule 4): Mode is "slot"
// (one sandbox per slot per repeat, a database swap per case) or "restart" (a fresh sandbox per
// run), with the reason.
type RunReport struct {
	Mode   string
	Reason string
}

// ReportingRunner is a case runner that reports the mode that actually ran, including a fall
// back during the run. The verify stage records it in the evidence ledger.
type ReportingRunner interface {
	RunReported(ctx context.Context, req RunRequest) ([]judge.Run, RunReport, error)
}

// Caps are the limits the trial enforces itself until J09 exists (R6.16).
type Caps struct {
	Investigation    time.Duration // from started_at; default 720 s (TM_INVESTIGATION_TIMEOUT_SECONDS, DEC-061)
	Sandboxes        int           // sandboxes one attempt runs on at once (S); default 2 (§33.15), used by the estimate (§35.2 rule 5)
	ProviderRequests int           // agent provider requests per investigation; default 12 (§35.5, J09)
	Mutation         time.Duration // wall-clock budget of one mutation run; default DefaultMutationBudget (P2-09)
}

// Config wires the trial.
type Config struct {
	Pool     *pgxpool.Pool
	Regs     []project.Registration
	RepoRoot string // holds contracts/*.schema.json and the registered contract, suite and fixture paths
	Agents   Agents
	Agent    AgentConfig
	Runner   CaseRunner // J03; nil makes the verify stage fail permanently
	Files    func(ctx context.Context, repoDir, sha string) (patch.Files, error)
	Clock    func() time.Time
	NewID    func(prefix string) string
	Caps     Caps
}

// Deps is the trial stage set.
type Deps struct {
	cfg    Config
	val    *Validator
	docs   *judge.DocumentValidator
	budget *budget.Budget
}

// New reads the schemas under RepoRoot and returns the stage set.
func New(cfg Config) (*Deps, error) {
	switch {
	case cfg.Pool == nil:
		return nil, errors.New("trial: no database pool")
	case cfg.Agents == nil:
		return nil, errors.New("trial: no agent service")
	case cfg.RepoRoot == "":
		return nil, errors.New("trial: no repo root")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.NewID == nil {
		cfg.NewID = storage.NewID
	}
	if cfg.Caps.Investigation <= 0 {
		cfg.Caps.Investigation = 720 * time.Second // DEC-061
	}
	if cfg.Caps.Sandboxes <= 0 {
		cfg.Caps.Sandboxes = 2 // §33.15, caserun.DefaultSlots
	}
	if cfg.Caps.ProviderRequests <= 0 {
		cfg.Caps.ProviderRequests = 12 // §35.5 rule 5
	}
	if cfg.Agent.Deadline <= 0 {
		cfg.Agent.Deadline = 120 * time.Second
	}
	if cfg.Files == nil {
		cfg.Files = func(ctx context.Context, dir, sha string) (patch.Files, error) {
			return patch.FromRepository(ctx, dir, sha)
		}
	}
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(cfg.RepoRoot, "contracts", name))
		if err != nil {
			return nil, fmt.Errorf("trial: %w", err)
		}
		return b, nil
	}
	agentIO, err := read("agent-io.schema.json")
	if err != nil {
		return nil, err
	}
	suite, err := read("case-suite.schema.json")
	if err != nil {
		return nil, err
	}
	verdict, err := read("verdict.schema.json")
	if err != nil {
		return nil, err
	}
	val, err := NewValidator(agentIO, suite)
	if err != nil {
		return nil, err
	}
	docs, err := judge.NewDocumentValidator(verdict)
	if err != nil {
		return nil, err
	}
	return &Deps{cfg: cfg, val: val, docs: docs, budget: &budget.Budget{Pool: cfg.Pool}}, nil
}

// Handler runs one trial job, dispatching on the lease's StageID.
func (d *Deps) Handler() worker.Handler {
	return func(ctx context.Context, l *queue.Lease) (worker.Result, error) {
		switch l.StageID {
		case "", StageDefense:
			return d.defense(ctx, l)
		case StageProsecute:
			return d.prosecute(ctx, l)
		case StageVerify:
			return d.verify(ctx, l)
		}
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: unknown stage %q", l.StageID))
	}
}
