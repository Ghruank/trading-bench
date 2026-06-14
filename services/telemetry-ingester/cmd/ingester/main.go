// Command ingester consumes bot telemetry into TimescaleDB and triggers the
// post-run scoring pipeline. See the service README for the data flow.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/trading-bench/telemetry-ingester/internal/config"
	"github.com/trading-bench/telemetry-ingester/internal/events"
	"github.com/trading-bench/telemetry-ingester/internal/ingest"
	"github.com/trading-bench/telemetry-ingester/internal/scorer"
	"github.com/trading-bench/telemetry-ingester/internal/store"
	"github.com/trading-bench/telemetry-ingester/internal/trigger"
	"github.com/trading-bench/telemetry-ingester/internal/validator"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg := config.Load()
	slog.Info("telemetry-ingester starting",
		"brokers", cfg.RedpandaBrokers, "redis", cfg.RedisAddr)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.NewTimescale(ctx, cfg.TimescaleDSN)
	if err != nil {
		slog.Error("connect timescaledb", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := db.Migrate(ctx); err != nil {
		slog.Error("migrate timescaledb", "err", err)
		os.Exit(1)
	}

	resolver := store.NewRunResolver(cfg.RedisAddr)
	defer resolver.Close()

	ingester := ingest.New(cfg, db, resolver)
	defer ingester.Close()

	corr := validator.New(cfg.RedisAddr, cfg.ReferenceEngineBin, db)
	defer corr.Close()

	score := scorer.New(cfg.RedisAddr, db)
	defer score.Close()

	eventsConsumer := events.New(cfg, trigger.New(corr, score))
	defer eventsConsumer.Close()

	// Run both consumers; the first to error cancels the other via ctx.
	errCh := make(chan error, 2)
	go func() { errCh <- ingester.Run(ctx) }()
	go func() { errCh <- eventsConsumer.Run(ctx) }()

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil {
			slog.Error("consumer exited with error", "err", err)
		}
		stop()
	}

	// Drain the second consumer so its deferred Close runs cleanly.
	<-errCh
	slog.Info("telemetry-ingester stopped")
}
