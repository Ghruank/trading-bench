package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/trading-bench/sandbox-runner/internal/broker"
	"github.com/trading-bench/sandbox-runner/internal/config"
	"github.com/trading-bench/sandbox-runner/internal/dockerapi"
	"github.com/trading-bench/sandbox-runner/internal/store"
)

// Pipeline implements consumer.Processor. Each call to Process is synchronous
// and drives the full build→run lifecycle for one submission.
type Pipeline struct {
	cfg   *config.Config
	dc    *dockerapi.Client
	redis *store.RedisStore
	pub   *broker.Publisher
	log   *slog.Logger
}

func New(cfg *config.Config, dc *dockerapi.Client, rs *store.RedisStore, pub *broker.Publisher, log *slog.Logger) *Pipeline {
	return &Pipeline{cfg: cfg, dc: dc, redis: rs, pub: pub, log: log}
}

// Process runs the full build-and-launch pipeline for one submission event.
// All failures are reported to Redis and Redpanda; the method never panics.
func (p *Pipeline) Process(ctx context.Context, event broker.Event) {
	id := event.SubmissionID
	log := p.log.With("submission_id", id, "language", event.Language)

	// Build and run work under {SubmissionsDir}/{id}/ which is a host bind-mount,
	// so subdirectory paths within it are valid Docker bind-mount sources when
	// expressed as {HostSubmissionsDir}/{id}/...
	submissionBase := filepath.Join(p.cfg.SubmissionsDir, id)
	srcDir := filepath.Join(submissionBase, "src")
	outputDir := filepath.Join(submissionBase, "output")

	// Host-side equivalents used for Docker bind mounts (DooD: the Docker
	// daemon resolves paths against the host filesystem, not the container).
	hostBase := filepath.Join(p.cfg.HostSubmissionsDir, id)
	hostSrcDir := filepath.Join(hostBase, "src")
	hostOutputDir := filepath.Join(hostBase, "output")

	// Clean up extracted source and compiled output when we're done. The
	// original archive ({submissionBase}/source.*) is retained for auditing.
	defer os.RemoveAll(srcDir)

	// ── a. Mark building ──────────────────────────────────────────────────────
	p.updateStatus(ctx, event, "building", "extracting archive")

	// ── b. Extract archive ────────────────────────────────────────────────────
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		p.fail(ctx, event, fmt.Sprintf("create src dir: %v", err))
		return
	}
	if err := extractArchive(event.ArchivePath, srcDir); err != nil {
		p.fail(ctx, event, fmt.Sprintf("extract archive: %v", err))
		return
	}

	// ── c. Build (or, for "binary", skip the build container) ─────────────────
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		p.fail(ctx, event, fmt.Sprintf("create output dir: %v", err))
		return
	}

	if event.Language == "binary" {
		// Pre-compiled submission: no build container. The archive carries a
		// ready executable (named "submission" or "main"); place it at
		// {outputDir}/solution with +x so the gVisor runner step below is
		// identical to the compiled path. It still runs under runsc with the
		// same resource limits, network isolation, and health-check loop.
		p.updateStatus(ctx, event, "building", "preparing binary")
		if err := prepareBinary(srcDir, outputDir); err != nil {
			p.fail(ctx, event, fmt.Sprintf("prepare binary: %v", err))
			return
		}
		log.Info("binary prepared — build skipped")
	} else {
		p.updateStatus(ctx, event, "building", "compiling")

		buildCtx, cancelBuild := context.WithTimeout(ctx, p.cfg.BuildTimeout)
		defer cancelBuild()

		buildLogs, buildErr := buildImage(buildCtx, p.dc, event.Language, srcDir, outputDir, hostSrcDir, hostOutputDir, log)
		if buildErr != nil {
			// ── d. Build failed ───────────────────────────────────────────────
			msg := fmt.Sprintf("build failed: %v\n%s", buildErr, truncate(buildLogs, 2000))
			log.Info("build failed", "err", buildErr)
			p.fail(ctx, event, msg)
			return
		}
		log.Info("build succeeded")
	}

	// ── e. Spawn gVisor runner ────────────────────────────────────────────────
	p.updateStatus(ctx, event, "starting", "launching sandbox")

	result, err := startRunner(ctx, p.dc, p.cfg, hostOutputDir, id, log)
	if err != nil {
		p.fail(ctx, event, fmt.Sprintf("start runner: %v", err))
		return
	}

	// ── f. Health-check loop ──────────────────────────────────────────────────
	healthCtx, cancelHealth := context.WithTimeout(ctx, 30*time.Second)
	defer cancelHealth()

	if err = waitHealthy(healthCtx, p.cfg.HealthCheckHost, result.HostPort, log); err != nil {
		log.Info("health check failed — removing container", "container_id", result.ContainerID)
		_ = p.dc.ContainerRemove(context.Background(), result.ContainerID)
		p.fail(ctx, event, fmt.Sprintf("health check: %v", err))
		return
	}

	// ── g. Mark running ───────────────────────────────────────────────────────
	log.Info("runner healthy", "host_port", result.HostPort, "container_id", result.ContainerID)
	if err = p.redis.SetStatus(ctx, store.Status{
		SubmissionID: id,
		Status:       "running",
		HostPort:     result.HostPort,
		ContainerID:  result.ContainerID,
	}); err != nil {
		log.Warn("redis running update error", "err", err)
	}
	_ = p.pub.PublishStatus(ctx, broker.Event{
		SubmissionID: id,
		ContestantID: event.ContestantID,
		Status:       "running",
		HostPort:     result.HostPort,
		ContainerID:  result.ContainerID,
	})

	// ── h. Auto-teardown after RunnerTimeout ──────────────────────────────────
	go stopRunner(result.ContainerID, p.cfg.RunnerTimeout, p.dc, log, func() {
		teardownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Remove the compiled binary once the container is gone.
		_ = os.RemoveAll(outputDir)

		if err := p.redis.SetStatus(teardownCtx, store.Status{
			SubmissionID: id,
			Status:       "completed",
			ContainerID:  result.ContainerID,
		}); err != nil {
			log.Warn("redis completed update error", "err", err)
		}
		_ = p.pub.PublishStatus(teardownCtx, broker.Event{
			SubmissionID: id,
			ContestantID: event.ContestantID,
			Status:       "completed",
		})
	})
}

// ── helpers ───────────────────────────────────────────────────────────────────

func (p *Pipeline) updateStatus(ctx context.Context, event broker.Event, status, message string) {
	id := event.SubmissionID
	if err := p.redis.SetStatus(ctx, store.Status{
		SubmissionID: id,
		Status:       status,
		Message:      message,
	}); err != nil {
		p.log.Warn("redis set status error", "submission_id", id, "err", err)
	}
	_ = p.pub.PublishStatus(ctx, broker.Event{
		SubmissionID: id,
		ContestantID: event.ContestantID,
		Status:       status,
		Message:      message,
	})
}

func (p *Pipeline) fail(ctx context.Context, event broker.Event, message string) {
	id := event.SubmissionID
	p.log.Info("submission failed", "submission_id", id, "message", message)
	if err := p.redis.SetStatus(ctx, store.Status{
		SubmissionID: id,
		Status:       "failed",
		Message:      message,
	}); err != nil {
		p.log.Warn("redis fail update error", "submission_id", id, "err", err)
	}
	_ = p.pub.PublishStatus(ctx, broker.Event{
		SubmissionID: id,
		ContestantID: event.ContestantID,
		Status:       "failed",
		Message:      message,
	})
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return "...(truncated)...\n" + s[len(s)-maxLen:]
}
