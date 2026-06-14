// Package config loads telemetry-ingester settings from the environment.
package config

import (
	"os"
	"strings"
)

// Config holds all runtime configuration for the ingester.
type Config struct {
	// RedpandaBrokers is the comma-split list of bootstrap brokers.
	RedpandaBrokers []string
	// TimescaleDSN is a libpq/pgx connection string for TimescaleDB.
	TimescaleDSN string
	// RedisAddr is host:port for the Redis used to resolve run IDs.
	RedisAddr string
	// ReferenceEngineBin is the path to the reference-engine binary the
	// correctness validator drives over stdin/stdout.
	ReferenceEngineBin string

	// Topic / consumer-group names. Defaulted; rarely overridden.
	TelemetryTopic string
	EventsTopic    string
	TelemetryGroup string
	EventsGroup    string
}

// Load reads configuration from environment variables, applying the defaults
// documented in the service README.
func Load() *Config {
	return &Config{
		RedpandaBrokers:    splitCSV(env("REDPANDA_BROKERS", "localhost:9092")),
		TimescaleDSN:       env("TIMESCALE_DSN", "postgres://bench:bench@localhost:5432/benchmarks"),
		RedisAddr:          env("REDIS_ADDR", "localhost:6379"),
		ReferenceEngineBin: env("REFERENCE_ENGINE_BIN", "reference-engine"),
		TelemetryTopic:     env("TELEMETRY_TOPIC", "bot-telemetry"),
		EventsTopic:        env("EVENTS_TOPIC", "submission-events"),
		TelemetryGroup:     env("TELEMETRY_GROUP", "telemetry-ingesters"),
		EventsGroup:        env("EVENTS_GROUP", "telemetry-ingesters-events"),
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
