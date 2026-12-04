// Command worker runs investigation stages from the job queue (design doc §14, §33.9). It is
// the only Time Machine process that talks to Docker (review F-12). Configuration comes from
// the environment; see .env.example at the repo root.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/agentkey"
	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/bisect"
	"timemachine/backend/internal/caserun"
	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/stages"
	"timemachine/backend/internal/trial"
	"timemachine/backend/internal/worker"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

// defaultLLMModel is the model the replay keys name when LLM_MODEL is unset (DEC-037, DEC-044).
// It is committed, not read from .env, so a fresh keyless install computes the same keys as the
// run that recorded the responses (review F-7). docker-compose.yml gives the agents the same value.
const defaultLLMModel = "openai/gpt-oss-120b"

// agentDeadline bounds one agent call (DEC-064). Groq allows this account 8,000 tokens per minute
// for openai/gpt-oss-120b, so a rate-limited call may be told to wait up to a minute; 120 s fits
// one such wait plus the request. It is not part of any replay key.
const agentDeadline = 120 * time.Second

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	root := env("TM_REPO_ROOT", "..")
	regs, err := project.LoadRegistrations(root)
	if err != nil {
		return fmt.Errorf("load service registrations: %w", err)
	}
	pool, err := pgxpool.New(ctx, env("TM_DATABASE_URL", "postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable"))
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()
	sandboxPool, err := pgxpool.New(ctx, env("TM_SANDBOX_DATABASE_URL", "postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable"))
	if err != nil {
		return fmt.Errorf("connect sandbox database: %w", err)
	}
	defer sandboxPool.Close()

	// The instance name scopes labels, clone names and the reaper (ERR-028).
	owner := env("TM_INSTANCE", "timemachine")
	perInv, _ := strconv.Atoi(env("TM_MAX_SANDBOXES_PER_INVESTIGATION", strconv.Itoa(sandbox.DefaultPerInvestigation)))
	global, _ := strconv.Atoi(env("TM_SANDBOXES_GLOBAL", "4"))
	engine := &replayengine.Engine{
		Docker:      sandbox.Docker{},
		Cloner:      &sandbox.Cloner{Admin: sandboxPool, Template: env("TM_FIXTURE_TEMPLATE", "payments_tpl_v1")},
		DBContainer: env("TM_SANDBOX_DB_CONTAINER", "time-machine-sandbox-db-1"),
		RunnerImage: env("TM_RUNNER_IMAGE", "tm-runner"),
		RuntimeImg:  env("TM_RUNTIME_IMAGE", "tm-runtime"),
		RepoRoot:    root,
		Inspector:   &inspector.Inspector{BaseURL: env("TM_INSPECTOR_DATABASE_URL", "postgres://inspector:inspector@127.0.0.1:55433/sandbox?sslmode=disable")},
		Admission:   sandbox.NewAdmission(global, perInv),
		Owner:       owner,
	}
	if err := engine.Prepare(ctx); err != nil {
		return fmt.Errorf("harden sandbox database: %w", err)
	}
	// Depth 4: two slots each take a clone per case (design §35.2 rule 6).
	clones := sandbox.NewClonePool(engine.Cloner, 4)
	clones.Tag = sandbox.OwnerTag(owner)
	clones.Start(ctx)
	engine.Pool = clones
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := clones.Close(cctx); err != nil {
			log.Error("close clone pool", "error", err)
		}
	}()

	agents, err := agentclient.New(root, env("TM_AGENTS_URL", "http://127.0.0.1:18090"))
	if err != nil {
		return fmt.Errorf("agent contract: %w", err)
	}
	q := &queue.Queue{Pool: pool}
	prompts, err := promptVersions(os.Getenv)
	if err != nil {
		return err
	}
	modes, err := llmModes(os.Getenv)
	if err != nil {
		return err
	}
	deps := &stages.Deps{
		Pool:      pool,
		Store:     &artifact.Store{Pool: pool, Dir: env("TM_ARTIFACT_DIR", filepath.Join(root, "var", "artifacts"))},
		Engine:    engine,
		Regs:      regs,
		RepoRoot:  root,
		Log:       log,
		Collector: stages.DefaultCollectorEnv(root),
		Agents: &stages.AgentConfig{
			Client: agents, LLMMode: modes["detective"],
			Model:          agentkey.Model{Name: env("LLM_MODEL", defaultLLMModel), MaxOutputTokens: 4000},
			PromptVersions: prompts,
			PolicyVersion:  "v3.1",
			Deadline:       agentDeadline,
		},
	}
	// The trial (Kiro, J05) runs its cases on the S09 case runner: reused slots with a database
	// swap per case, restart per case for stateful candidates (DEC-038, DEC-048). RQ-8.
	// 12 minutes (DEC-061, ERR-055): the prelude (~80 s) plus two measured refund attempts of
	// 2.5 to 3.7 min each did not fit in DEC-049's 8 minutes on the demo laptop.
	timeout, err := strconv.Atoi(env("TM_INVESTIGATION_TIMEOUT_SECONDS", "720"))
	if err != nil || timeout <= 0 {
		return fmt.Errorf("TM_INVESTIGATION_TIMEOUT_SECONDS must be a positive integer: %q", env("TM_INVESTIGATION_TIMEOUT_SECONDS", "720"))
	}
	trialStages, err := trial.New(trial.Config{
		Pool: pool, Regs: regs, RepoRoot: root, Agents: agents,
		Agent: trial.AgentConfig{
			LLMMode: deps.Agents.LLMMode, Model: deps.Agents.Model, PolicyVersion: deps.Agents.PolicyVersion, Deadline: deps.Agents.Deadline,
			Modes:          map[string]string{"defense": modes["defense"], "prosecutor": modes["prosecutor"]},
			PromptVersions: map[string]string{"defense": prompts["defense"], "prosecutor": prompts["prosecutor"]},
		},
		Runner: caserun.New(engine, deps.MockPlan),
		Caps:   trial.Caps{Investigation: time.Duration(timeout) * time.Second},
	})
	if err != nil {
		return fmt.Errorf("trial: %w", err)
	}
	deps.TrialInstalled = true
	handlers := deps.Handlers()
	handlers[stages.JobTrial] = trialStages.Handler()
	// Git bisect (Claude Code CB2, P2-03): one job per step, replayed as the J07 counterfactual is.
	handlers[bisect.JobBisect] = (&bisect.Runner{Pool: pool, RepoRoot: root, Regs: regs, Replayer: bisect.EngineReplayer{Stages: deps}}).Handle
	// Flaky-failure reproduction trials (P2-08): one job per run, replayed as the baseline is.
	// Mutation testing of the Prosecutor's tests (P2-09): one job per run, the visible cases against mutants.
	handlers[queue.JobMutation] = trialStages.MutationHandler()
	handlers[queue.JobReproTrial] = (&reprotrial.Runner{Pool: pool, Regs: regs,
		Replayer: reprotrial.EngineReplay{Scenario: deps.Scenario, Engine: deps.Engine}}).Handle

	id := env("TM_WORKER_ID", hostname())
	concurrency, err := workerConcurrency(os.Getenv("TM_WORKER_CONCURRENCY"))
	if err != nil {
		return err
	}
	w := &worker.Worker{
		Queue:       q,
		ID:          id,
		Concurrency: concurrency,
		Handlers:    handlers,
		Log:         log,
		Housekeeping: []func(context.Context) error{
			func(ctx context.Context) error {
				ids, err := q.SweepExhausted(ctx)
				if len(ids) > 0 {
					log.Warn("swept exhausted jobs", "jobs", ids)
				}
				return err
			},
			func(ctx context.Context) error {
				rep, err := engine.Docker.Reap(ctx, engine.Cloner, engine.DBContainer, owner, func(ref sandbox.RunRef) bool {
					return clones.Owns(ref) || stages.RunActive(ctx, pool, ref)
				})
				if len(rep.Runs) > 0 || len(rep.Databases) > 0 {
					log.Warn("reaped sandbox leftovers", "runs", rep.Runs, "databases", rep.Databases)
				}
				return err
			},
		},
	}
	log.Info("worker started", "id", id, "concurrency", concurrency, "sandboxes_global", global, "sandboxes_per_investigation", perInv)
	return w.Run(ctx)
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "worker"
	}
	return h
}
