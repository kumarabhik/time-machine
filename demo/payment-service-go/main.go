// Command payment-service is the synthetic demo service that Time Machine investigates.
// All configuration comes from the environment; see README.md in this folder.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	tmsdk "timemachine/sdk"

	"paymentservice/api"
	"paymentservice/gateway"
	"paymentservice/ids"
	"paymentservice/payment"
	"paymentservice/refund"
	"paymentservice/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("payment-service stopped", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Injected clock and seeded RNG make replays deterministic (§32.3).
	var clock tmsdk.Clock = tmsdk.SystemClock{}
	if ft := os.Getenv("FROZEN_TIME"); ft != "" {
		t, err := time.Parse(time.RFC3339, ft)
		if err != nil {
			return fmt.Errorf("FROZEN_TIME: %w", err)
		}
		clock = tmsdk.FixedClock{T: t}
	}
	seed, err := strconv.ParseUint(env("RNG_SEED", "1"), 10, 64)
	if err != nil {
		return fmt.Errorf("RNG_SEED: %w", err)
	}

	pool, err := pgxpool.New(ctx, env("DATABASE_URL", "postgres://app:app@localhost:5432/payments?sslmode=disable"))
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	idGen := ids.New(seed)
	gw := &gateway.HTTP{BaseURL: env("GATEWAY_URL", "http://localhost:9090"), Client: &http.Client{Timeout: 5 * time.Second}}
	st := store.NewPostgres(pool)
	h := &api.Handler{
		Payments: &payment.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
		Refunds:  &refund.Service{Store: st, Gateway: gw, IDs: idGen, Clock: clock},
	}

	// Telemetry goes to Time Machine when configured; otherwise events are discarded.
	var sink tmsdk.Sink = discardSink{}
	var collector *tmsdk.Collector
	if url := os.Getenv("TM_INGEST_URL"); url != "" {
		collector = tmsdk.NewCollector(&tmsdk.HTTPSender{URL: url, Token: os.Getenv("TM_INGEST_TOKEN")}, tmsdk.CollectorConfig{})
		sink = collector
	}
	hostname, _ := os.Hostname()
	deploymentID := env("DEPLOYMENT_ID", "local")
	handler := tmsdk.Recover(tmsdk.Config{
		Service:         env("SERVICE_NAME", "payment-service"),
		Environment:     env("ENVIRONMENT", "development"),
		DeploymentID:    deploymentID,
		ProducerID:      hostname + "/" + deploymentID,
		AppModulePrefix: "paymentservice/",
		Sink:            sink,
		Clock:           clock,
	})(h.Routes())

	srv := &http.Server{
		Addr:              ":" + env("PORT", "8080"),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("payment-service listening", "addr", srv.Addr, "deployment_id", deploymentID)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if collector != nil {
		if err := collector.Close(shutdownCtx); err != nil {
			log.Warn("telemetry flush incomplete", "error", err)
		}
	}
	return nil
}

type discardSink struct{}

func (discardSink) Enqueue(tmsdk.Event) bool { return true }
