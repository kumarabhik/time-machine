// Package stages holds the investigation stages the worker runs (design doc §14.1, §14.2):
// evidence and manifest, reproduction, and the cancel finisher. The Patch Court trial stage
// (J05) is Kiro's and plugs in through the same Handler shape (docs/WORK_SPLIT.md).
package stages

import (
	"context"
	"log/slog"
	"runtime"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/collector"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/worker"
)

// Job types.
const (
	JobInvestigate   = "investigate"                 // QUEUED -> evidence -> manifest (queued by investigation.Start)
	JobBuildManifest = "build_manifest"              // after context arrives (queued by SubmitContext)
	JobReproduce     = "reproduce"                   // baseline replay
	JobFinishCancel  = investigation.JobFinishCancel // CANCELLING -> CANCELLED after cleanup (queued by Cancel)
	JobAnalyze       = "analyze"                     // Detective hypotheses (queued after a MATCHED baseline)
	JobTrial         = "trial"                       // Kiro's trial stage (J05), when installed
)

// Deps are what the stages need.
type Deps struct {
	Pool      *pgxpool.Pool
	Store     *artifact.Store
	Engine    *replayengine.Engine
	Regs      []project.Registration
	RepoRoot  string
	Log       *slog.Logger
	Collector collector.Env
	// Agents is how stages reach the agent service (nil: analyze jobs fail permanently).
	Agents *AgentConfig
	// TrialInstalled is set when Kiro's trial handler is registered under JobTrial.
	TrialInstalled bool
	// Replayer runs a scenario for the branch stage; nil uses Engine. Tests supply a fake, so the
	// stage's own logic is checked without Docker.
	Replayer Replayer
	// CleanupRun overrides sandbox cleanup (tests); nil uses Engine.Docker.CleanupRun.
	CleanupRun func(ctx context.Context, runID string, generation int) error
}

// Handlers maps every job type this package runs to its stage.
func (d *Deps) Handlers() map[string]worker.Handler {
	return map[string]worker.Handler{
		JobInvestigate:    d.Manifest,
		JobBuildManifest:  d.Manifest,
		JobReproduce:      d.Reproduce,
		JobFinishCancel:   d.FinishCancel,
		JobAnalyze:        d.Analyze,
		JobExperiment:     d.Experiment,
		JobCounterfactual: d.Counterfactual,
		JobBranch:         d.Branch,
	}
}

// Replayer replays a scenario on a commit in a sandbox. *replayengine.Engine is the real one.
type Replayer interface {
	ReplayScenario(ctx context.Context, reg project.Registration, commitSHA string, overlay map[string][]byte, runID string, generation int, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error)
}

func (d *Deps) replayer() Replayer {
	if d.Replayer != nil {
		return d.Replayer
	}
	return d.Engine
}

// DefaultCollectorEnv describes this worker's build environment for the manifest. The compiler
// version is the pinned builder image of the registration recipe, not this process's Go.
func DefaultCollectorEnv(root string) collector.Env {
	return collector.Env{RepoRoot: root, CompilerVersion: "golang:1.26-bookworm", OS: "linux", Arch: runtime.GOARCH, RNGSeed: 42}
}

// RunActive reports whether a sandbox run is still owned: run IDs are job IDs and generations
// are fencing tokens, so a run is active only while that job is RUNNING with that exact token
// (§33.9: cleanup targets an exact run and generation, never an investigation).
func RunActive(ctx context.Context, pool *pgxpool.Pool, ref sandbox.RunRef) bool {
	var ok bool
	job := ref.RunID
	if m := jobRun.FindStringSubmatch(ref.RunID); m != nil {
		job = m[1] // <job>_h1 (an experiment run) belongs to its job
	}
	err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE id = $1 AND fencing_token = $2 AND status = 'RUNNING')`,
		job, ref.Generation).Scan(&ok)
	return err != nil || ok // unsure means active: never reap what might be in use
}
