package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/trading-bench/upload-api/internal/api"
	"github.com/trading-bench/upload-api/internal/broker"
	"github.com/trading-bench/upload-api/internal/config"
	"github.com/trading-bench/upload-api/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg := config.Load()
	log.Info("starting upload-api",
		"port", cfg.Port,
		"submissions_dir", cfg.SubmissionsDir,
		"max_file_mb", cfg.MaxFileSizeMB,
		"brokers", cfg.RedpandaBrokers,
	)

	pub := broker.NewPublisher(cfg)
	defer pub.Close()

	red := store.NewRedisStore(cfg)
	defer red.Close()

	h := api.NewHandler(cfg, pub, red, log)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/submit", h.Submit)
	mux.HandleFunc("GET /api/v1/submit/{submission_id}/status", h.Status)
	mux.HandleFunc("GET /healthz", h.Healthz)

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: requestLogger(log, mux),
		// Large read timeout to accommodate 50 MB uploads on slow connections.
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info("shutdown signal received")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Error("shutdown error", "err", err)
	}
	log.Info("server stopped")
}

// requestLogger is a minimal middleware that logs every request with method,
// path, and wall-clock duration. It wraps the ResponseWriter to capture the
// status code without a heavy dependency.
func requestLogger(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rw, r)
		log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.code,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.code = code
	sr.ResponseWriter.WriteHeader(code)
}
