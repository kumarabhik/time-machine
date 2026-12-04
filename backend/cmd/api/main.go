// Command api runs the Time Machine control-plane API.
// Configuration comes from the environment; see .env.example at the repo root.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/access"
	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/autoinvestigate"
	"timemachine/backend/internal/bisect"
	"timemachine/backend/internal/branch"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/deployment"
	"timemachine/backend/internal/evaluation"
	"timemachine/backend/internal/explorer"
	"timemachine/backend/internal/github"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/jury"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/mutation"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/telemetry"
	"timemachine/backend/internal/timeline"
	"timemachine/backend/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("api stopped", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

func run(log *slog.Logger) error {
	// Validate configuration before touching the database (fail fast, no side effects).
	key, err := redactionKey(os.Getenv)
	if err != nil {
		return err
	}
	// Automatic investigation (P2-14): off unless TM_AUTO_INVESTIGATE=on; a bad setting refuses to start.
	autoCfg, err := autoinvestigate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, env("TM_DATABASE_URL", "postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable"))
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	ms, err := storage.LoadMigrations(migrations.FS)
	if err != nil {
		return err
	}
	applied, err := storage.Migrate(ctx, pool, ms)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	log.Info("migrations", "applied", applied, "checksum", storage.SetChecksum(ms))

	root := env("TM_REPO_ROOT", "..")
	regs, err := project.LoadRegistrations(root)
	if err != nil {
		return fmt.Errorf("load service registrations: %w", err)
	}
	if err := project.Bootstrap(ctx, pool, project.Config{
		RepoRoot:    root,
		AdminEmail:  os.Getenv("TM_ADMIN_EMAIL"),
		AdminToken:  os.Getenv("TM_ADMIN_TOKEN"),
		IngestToken: os.Getenv("TM_INGEST_TOKEN"),
		GuestToken:  os.Getenv("TM_GUEST_TOKEN"),
	}, regs); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	for _, reg := range regs {
		dir := filepath.Join(root, reg.Repository.LocalPath)
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			log.Warn("repository not found; build it with scripts/build_demo_history.py", "service", reg.Service, "path", dir)
			continue
		}
		n, err := repository.Import(ctx, pool, "rep_"+reg.Repository.Name, dir)
		if err != nil {
			return fmt.Errorf("import commits for %s: %w", reg.Service, err)
		}
		log.Info("commits imported", "service", reg.Service, "new", n)
	}

	demoCfg, cookieSecure, err := demoConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("demo policy: %w", err)
	}
	ghCfg, err := githubConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("github: %w", err)
	}
	srv := &httpapi.Server{
		Deployments: &deployment.Service{Pool: pool},
		Telemetry: &telemetry.Service{Pool: pool, Clock: systemClock{},
			Redactor: telemetry.PseudonymRedactor{Key: key}},
		Timeline: &timeline.Service{Pool: pool},
		Investigations: &investigation.Starter{
			Pool:          pool,
			Store:         &artifact.Store{Pool: pool, Dir: env("TM_ARTIFACT_DIR", filepath.Join(root, "var", "artifacts"))},
			PolicyVersion: "v3.1",
			LLMMode:       env("LLM_MODE", "replay"),
			Redactor:      telemetry.PseudonymRedactor{Key: key},
		},
		LLMMode:  env("LLM_MODE", "replay"),
		RepoRoot: root,
		Regs:     regs,
		// Guest demo policy (DEC-063); guests are refused unless TM_DEMO_GUEST_MODE=true.
		Demo:     &demo.Service{Pool: pool, Config: demoCfg},
		Access:   &access.Service{Pool: pool},
		Branches: &branch.Service{Pool: pool},
		// Flaky-failure reproduction trials (P2-08).
		ReproductionTrials: &reprotrial.Service{Pool: pool},
		MutationRuns:       &mutation.Service{Pool: pool},
		CookieSecure:       cookieSecure,
		// Human-approved pull requests (P2-04): dry runs only unless GITHUB_REPOSITORY and GITHUB_TOKEN are set.
		PullRequests: &github.PullRequests{
			Pool: pool, RepoRoot: root, Regs: regs, Repository: ghCfg.Repository, Token: ghCfg.Token,
			BaseBranch: ghCfg.BaseBranch, Client: &github.Client{}, Now: systemClock{}.Now,
		},
		// Git bisect (P2-03): the range is computed from the same allowlisted repositories.
		Bisects: &bisect.Service{Pool: pool, RepoRoot: root, Regs: regs},
		// Human jury (P2-05): logged overrides; the Judge's verdict never changes.
		Jury: &jury.Service{Pool: pool},
		// Evaluation dashboard (P2-19): metrics from stored data, never estimated.
		// Ledger anchors live in files outside the database (P2-28, A33.17).
		Anchors:    &ledger.Anchors{Dir: env("TM_LEDGER_ANCHOR_DIR", filepath.Join(root, "var", "ledger-anchors"))},
		Evaluation: &evaluation.Service{Pool: pool, Now: systemClock{}.Now},
		// Explorer (P2-12, P2-16): dependency graph and trace correlation, read-only.
		Explorer: &explorer.Service{Pool: pool, Regs: regs},
	}
	// The monitor starts investigations through the same starter as the API; Run returns at once when off.
	srv.AutoInvestigation = &autoinvestigate.Monitor{Pool: pool, Starter: srv.Investigations, Config: autoCfg, Log: log}
	go srv.AutoInvestigation.Run(ctx, time.Minute)
	router, err := httpapi.NewRouter(srv, &auth.Resolver{Pool: pool}, log)
	if err != nil {
		return err
	}
	// GitHub webhooks (P2-15) are verified on the raw body, so they are served ahead of the router.
	handler := mountWebhook(router, &github.Webhook{
		Pool: pool, Secret: []byte(ghCfg.WebhookSecret), Deployments: srv.Deployments, Log: log,
	})

	httpSrv := &http.Server{
		Addr:              env("TM_HTTP_ADDR", "127.0.0.1:18080"),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: SSE streams are long-lived; handlers bound their own work.
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", httpSrv.Addr, "services", len(regs))
		errCh <- httpSrv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}
