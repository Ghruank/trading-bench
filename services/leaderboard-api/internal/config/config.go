// Package config loads leaderboard-api settings from the environment.
package config

import (
	"os"
	"strings"
)

// Config holds all runtime configuration.
type Config struct {
	RedpandaBrokers  []string
	RedisAddr        string
	TimescaleDSN     string
	Port             string
	CORSOrigin       string
	SubmissionsTopic string
}

// Load reads configuration from environment variables, applying the documented
// defaults.
func Load() *Config {
	return &Config{
		RedpandaBrokers:  splitCSV(env("REDPANDA_BROKERS", "redpanda:9092")),
		RedisAddr:        env("REDIS_ADDR", "redis:6379"),
		TimescaleDSN:     env("TIMESCALE_DSN", "postgres://bench:bench@timescaledb:5432/benchmarks"),
		Port:             env("PORT", "8090"),
		CORSOrigin:       env("CORS_ORIGIN", "http://localhost:5173"),
		SubmissionsTopic: env("SUBMISSIONS_TOPIC", "submission-events"),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
