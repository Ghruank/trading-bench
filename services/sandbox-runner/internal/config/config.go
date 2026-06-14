package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port               string
	RedpandaBrokers    []string
	SubmissionsTopic   string
	RedisAddr          string
	SubmissionsDir     string
	HostSubmissionsDir string
	RunnerTimeout      time.Duration
	BuildTimeout       time.Duration
	ContestantNet      string
	RunnerImage        string
	HostPortMin        int
	HostPortMax        int
	// HealthCheckHost is the hostname used when polling contestant containers'
	// /health endpoint after startup. Defaults to "localhost" for standalone use.
	// Set to "host.docker.internal" when sandbox-runner is itself containerised
	// (Docker-out-of-Docker) so it can reach ports bound on the host.
	HealthCheckHost string
}

func Load() *Config {
	return &Config{
		Port:             getenv("PORT", "8082"),
		RedpandaBrokers:  strings.Split(getenv("REDPANDA_BROKERS", "localhost:9092"), ","),
		SubmissionsTopic: "submission-events",
		RedisAddr:        getenv("REDIS_ADDR", "localhost:6379"),
		SubmissionsDir:   getenv("SUBMISSIONS_DIR", "./submissions"),
		RunnerTimeout:    duration("RUNNER_TIMEOUT_MINUTES", 10),
		BuildTimeout:     duration("BUILD_TIMEOUT_MINUTES", 5),
		ContestantNet:    "contestant-net",
		RunnerImage:      "debian:12-slim",
		HostPortMin:      10000,
		HostPortMax:      20000,
		HealthCheckHost: getenv("HEALTH_CHECK_HOST", "localhost"),
		// HostSubmissionsDir is the HOST-side absolute path that corresponds to
		// SubmissionsDir inside this container. Docker-out-of-Docker bind mounts
		// are resolved by the Docker daemon against the host filesystem, so build
		// and runner containers must be given the host path, not the container
		// path. Defaults to SubmissionsDir so standalone (non-containerised) runs
		// work without any extra configuration.
		HostSubmissionsDir: getenv("HOST_SUBMISSIONS_DIR", getenv("SUBMISSIONS_DIR", "./submissions")),
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func duration(key string, defaultMinutes int) time.Duration {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Minute
		}
	}
	return time.Duration(defaultMinutes) * time.Minute
}
