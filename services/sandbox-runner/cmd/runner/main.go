package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/trading-bench/sandbox-runner/internal/broker"
	"github.com/trading-bench/sandbox-runner/internal/config"
	"github.com/trading-bench/sandbox-runner/internal/consumer"
	"github.com/trading-bench/sandbox-runner/internal/dockerapi"
	"github.com/trading-bench/sandbox-runner/internal/pipeline"
	"github.com/trading-bench/sandbox-runner/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg := config.Load()

	dc := dockerapi.NewClient()

	redis := store.NewRedisStore(cfg)
	defer redis.Close()

	pub := broker.NewPublisher(cfg)
	defer pub.Close()

	proc := pipeline.New(cfg, dc, redis, pub, log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Info("sandbox-runner starting",
		"brokers", cfg.RedpandaBrokers,
		"topic", cfg.SubmissionsTopic,
	)
	consumer.Run(ctx, cfg, proc, log)
	log.Info("sandbox-runner stopped")
}
