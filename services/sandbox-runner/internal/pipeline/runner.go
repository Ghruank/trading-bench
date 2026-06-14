package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"time"

	"github.com/trading-bench/sandbox-runner/internal/config"
	"github.com/trading-bench/sandbox-runner/internal/dockerapi"
)

// RunnerResult holds metadata for a successfully started runner container.
type RunnerResult struct {
	ContainerID string
	HostPort    int
}

// startRunner creates and starts a gVisor-sandboxed container running the
// compiled solution binary. The container is named contestant-{submissionID},
// connected to the isolated contestant-net bridge network, and bound to a
// random host port in [cfg.HostPortMin, cfg.HostPortMax].
//
// hostOutputDir is the HOST-filesystem path for the output directory so the
// Docker daemon can resolve the bind mount (DooD requirement).
func startRunner(ctx context.Context, dc *dockerapi.Client, cfg *config.Config, hostOutputDir, submissionID string, log *slog.Logger) (*RunnerResult, error) {
	if err := dc.EnsureNetwork(ctx, cfg.ContestantNet); err != nil {
		return nil, fmt.Errorf("ensure network %q: %w", cfg.ContestantNet, err)
	}

	hostPort := pickPort(cfg.HostPortMin, cfg.HostPortMax)
	portKey := "8080/tcp"

	spec := dockerapi.ContainerSpec{
		Image: cfg.RunnerImage,
		Cmd:   []string{"/solution"},
		Env:   []string{"GOMAXPROCS=2", "PORT=8080"},
		ExposedPorts: map[string]struct{}{
			portKey: {},
		},
		HostConfig: dockerapi.HostConfig{
			Runtime: "runsc", // gVisor
			// Use the HOST path for the bind mount (DooD requirement).
			Binds: []string{hostOutputDir + "/solution:/solution:ro"},
			Memory:  512 * 1024 * 1024, // 512 MiB (spec: 512MB RAM)
			NanoCPUs: 2_000_000_000,    // 2 CPUs (spec: 2 CPUs)
			// Bind on all interfaces (not just loopback) so that when
			// sandbox-runner is itself containerised it can reach these ports
			// via the host gateway address (see HEALTH_CHECK_HOST config).
			PortBindings: map[string][]dockerapi.PortBinding{
				portKey: {{HostIP: "0.0.0.0", HostPort: fmt.Sprintf("%d", hostPort)}},
			},
		},
		NetworkingConfig: &dockerapi.NetworkingConfig{
			EndpointsConfig: map[string]*dockerapi.EndpointSettings{
				cfg.ContestantNet: {},
			},
		},
	}

	resp, err := dc.ContainerCreate(ctx, "contestant-"+submissionID, spec)
	if err != nil {
		return nil, fmt.Errorf("create runner container: %w", err)
	}

	if err = dc.ContainerStart(ctx, resp.ID); err != nil {
		_ = dc.ContainerRemove(context.Background(), resp.ID)
		return nil, fmt.Errorf("start runner container: %w", err)
	}

	return &RunnerResult{ContainerID: resp.ID, HostPort: hostPort}, nil
}

// waitHealthy polls GET http://{host}:{port}/health every 2 s until it
// receives HTTP 200 or the context deadline expires. Pass host="localhost"
// for standalone use; pass cfg.HealthCheckHost when containerised.
func waitHealthy(ctx context.Context, host string, hostPort int, log *slog.Logger) error {
	url := fmt.Sprintf("http://%s:%d/health", host, hostPort)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	hc := &http.Client{Timeout: time.Second}

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("health check timed out: %w", ctx.Err())
		case <-ticker.C:
			resp, err := hc.Get(url)
			if err != nil {
				log.Debug("health not ready", "port", hostPort, "err", err)
				continue
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			log.Debug("health bad status", "port", hostPort, "status", resp.StatusCode)
		}
	}
}

// stopRunner stops and removes the runner container after timeout elapses.
// It runs in a goroutine with a fresh context, independent of the pipeline.
// After removing the container it calls onDone to update Redis/Redpanda.
func stopRunner(containerID string, timeout time.Duration, dc *dockerapi.Client, log *slog.Logger, onDone func()) {
	time.Sleep(timeout)
	ctx := context.Background()
	log.Info("runner timeout — stopping container", "container_id", containerID)

	if err := dc.ContainerStop(ctx, containerID); err != nil && !dockerapi.IsNotFound(err) {
		log.Warn("container stop error", "container_id", containerID, "err", err)
	}
	if err := dc.ContainerRemove(ctx, containerID); err != nil && !dockerapi.IsNotFound(err) {
		log.Warn("container remove error", "container_id", containerID, "err", err)
	}

	if onDone != nil {
		onDone()
	}
}

func pickPort(min, max int) int {
	return min + rand.Intn(max-min+1)
}
