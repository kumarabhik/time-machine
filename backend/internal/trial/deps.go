package trial

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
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
	LLMMode        string // live | replay
	Model          agentkey.Model
	PromptVersions map[string]string // role -> prompt version
	PolicyVersion  string
	Deadline       time.Duration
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

// Caps are the limits the trial enforces itself until J09 exists (R6.16).
type Caps struct {
	Investigation time.Duration // from started_at; default 300 s (TM_INVESTIGATION_TIMEOUT_SECONDS)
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
type Deps struct{}

// New reads the schemas under RepoRoot and returns the stage set.
func New(cfg Config) (*Deps, error) { return nil, errors.New("trial: New not implemented") }

// Handler runs one trial job, dispatching on the lease's StageID.
func (d *Deps) Handler() worker.Handler {
	return func(ctx context.Context, l *queue.Lease) (worker.Result, error) {
		return worker.Result{}, errors.New("trial: Handler not implemented")
	}
}
