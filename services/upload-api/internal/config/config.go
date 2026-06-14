package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds all runtime configuration, populated from environment variables.
type Config struct {
	Port             string
	RedpandaBrokers  []string
	SubmissionsTopic string
	RedisAddr        string
	SubmissionsDir   string
	MaxFileSizeMB    int64
	MaxFileSizeBytes int64
}

// Load reads environment variables and returns a Config with sensible defaults.
func Load() *Config {
	maxMB := int64(50)
	if v := os.Getenv("MAX_FILE_SIZE_MB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			maxMB = n
		}
	}

	brokerStr := getenv("REDPANDA_BROKERS", "localhost:9092")

	return &Config{
		Port:             getenv("PORT", "8081"),
		RedpandaBrokers:  strings.Split(brokerStr, ","),
		SubmissionsTopic: "submission-events",
		RedisAddr:        getenv("REDIS_ADDR", "localhost:6379"),
		SubmissionsDir:   getenv("SUBMISSIONS_DIR", "./submissions"),
		MaxFileSizeMB:    maxMB,
		MaxFileSizeBytes: maxMB * 1024 * 1024,
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
