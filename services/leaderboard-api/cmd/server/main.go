// Command server runs the leaderboard-api: REST snapshots, a live WebSocket
// stream, and a per-submission drill-down. See the service README.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/trading-bench/leaderboard-api/internal/cache"
	"github.com/trading-bench/leaderboard-api/internal/config"
	"github.com/trading-bench/leaderboard-api/internal/events"
	"github.com/trading-bench/leaderboard-api/internal/hub"
	"github.com/trading-bench/leaderboard-api/internal/server"
	"github.com/trading-bench/leaderboard-api/internal/service"
	"github.com/trading-bench/leaderboard-api/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	cfg := config.Load()
	slog.Info("leaderboard-api starting", "port", cfg.Port, "redis", cfg.RedisAddr, "cors_origin", cfg.CORSOrigin)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// ── stores ────────────────────────────────────────────────────────────────
	redisStore := store.NewRedis(cfg.RedisAddr)
	defer redisStore.Close()
	if err := redisStore.Ping(ctx); err != nil {
		slog.Error("connect redis", "err", err)
		os.Exit(1)
	}
	if err := redisStore.EnableKeyspaceNotifications(ctx); err != nil {
		// Non-fatal: REST + status updates still work; only live leaderboard
		// push degrades to "on next status event".
		slog.Warn("could not enable keyspace notifications", "err", err)
	}

	ts, err := store.NewTimescale(ctx, cfg.TimescaleDSN)
	if err != nil {
		slog.Error("connect timescaledb", "err", err)
		os.Exit(1)
	}
	defer ts.Close()

	// ── components ──────────────────────────────────────────────────────────────
	contestants := cache.New()
	svc := service.New(redisStore, ts, contestants)

	wsHub := hub.New()
	go wsHub.Run(ctx)

	// submission-events: contestant cache + live status_update broadcasts.
	consumer := events.New(cfg.RedpandaBrokers, cfg.SubmissionsTopic, contestants, wsHub)
	defer consumer.Close()
	go func() {
		if err := consumer.Run(ctx); err != nil {
			slog.Error("events consumer exited", "err", err)
		}
	}()

	// leaderboard ZSET changes → rebuild + broadcast snapshot.
	go broadcastOnChange(ctx, redisStore.WatchLeaderboard(ctx), svc, wsHub)

	// ── HTTP server ───────────────────────────────────────────────────────────
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(cfg, svc, wsHub).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	slog.Info("leaderboard-api stopped")
}

// broadcastOnChange rebuilds the snapshot and broadcasts it whenever the
// leaderboard ZSET changes.
func broadcastOnChange(ctx context.Context, changes <-chan struct{}, svc *service.Service, wsHub *hub.Hub) {
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-changes:
			if !ok {
				return
			}
			frame, err := svc.SnapshotFrame(ctx)
			if err != nil {
				slog.Error("rebuild snapshot on change", "err", err)
				continue
			}
			wsHub.Broadcast(frame)
		}
	}
}
