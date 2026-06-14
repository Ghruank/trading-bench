package pipeline

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/trading-bench/sandbox-runner/internal/dockerapi"
)

type langConfig struct {
	image   string
	command string // passed to /bin/sh -c inside the container
}

var buildConfigs = map[string]langConfig{
	"rust": {
		image:   "rust:1.78-slim",
		command: "cargo build --release --target-dir /tmp/target && cp /tmp/target/release/solution /output/solution",
	},
	"go": {
		image: "golang:1.22-alpine",
		// Use "." (current package) rather than "./..." to avoid Go 1.21+
		// workspace/module-resolution edge cases inside the build container.
		command: "go build -o /output/solution .",
	},
	"cpp": {
		image:   "gcc:13",
		command: "g++ -O2 -o /output/solution *.cpp",
	},
}

// buildImage compiles contestant code in a language-appropriate Docker container.
//
// srcDir and outputDir are the container-local paths used for file I/O by
// sandbox-runner itself. hostSrcDir and hostOutputDir are the corresponding
// HOST-filesystem paths that the Docker daemon uses when resolving bind mounts
// for the build container (required for Docker-out-of-Docker setups where
// sandbox-runner is itself a container).
func buildImage(ctx context.Context, dc *dockerapi.Client, language, srcDir, outputDir, hostSrcDir, hostOutputDir string, log *slog.Logger) (string, error) {
	lc, ok := buildConfigs[language]
	if !ok {
		return "", fmt.Errorf("unsupported language: %q", language)
	}

	spec := dockerapi.ContainerSpec{
		Image:      lc.image,
		Cmd:        []string{"/bin/sh", "-c", lc.command},
		WorkingDir: "/src",
		HostConfig: dockerapi.HostConfig{
			// Bind mounts use HOST paths (hostSrcDir / hostOutputDir) because
			// the Docker daemon resolves them against the host filesystem.
			Binds: []string{
				hostSrcDir + ":/src:ro",
				hostOutputDir + ":/output",
			},
			NetworkMode: "none", // build containers have no network access
			Memory:      512 * 1024 * 1024, // 512 MiB
			NanoCPUs:    1_000_000_000,     // 1 CPU
		},
	}

	resp, err := dc.ContainerCreate(ctx, "", spec)
	if err != nil {
		return "", fmt.Errorf("create build container: %w", err)
	}
	containerID := resp.ID

	defer func() {
		rmCtx := context.Background()
		_ = dc.ContainerRemove(rmCtx, containerID)
	}()

	if err = dc.ContainerStart(ctx, containerID); err != nil {
		return "", fmt.Errorf("start build container: %w", err)
	}

	exitCode, err := dc.ContainerWait(ctx, containerID, "not-running")
	if err != nil {
		return "", fmt.Errorf("wait build container: %w", err)
	}

	logs, logErr := dc.ContainerLogs(ctx, containerID)
	if logErr != nil {
		log.Warn("could not capture build logs", "err", logErr)
	}

	if exitCode != 0 {
		return logs, fmt.Errorf("build exited with code %d", exitCode)
	}
	return logs, nil
}
