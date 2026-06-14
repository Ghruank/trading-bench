package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
	"github.com/trading-bench/upload-api/internal/config"
)

// Status is the document stored in Redis and returned by the status endpoint.
type Status struct {
	SubmissionID string `json:"submission_id"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}

// ErrNotFound is returned by GetStatus when the submission_id is unknown.
var ErrNotFound = errors.New("submission not found")

// RedisStore wraps a go-redis client with typed methods for submission state.
type RedisStore struct {
	client *redis.Client
}

// NewRedisStore connects to Redis using the address in cfg.
func NewRedisStore(cfg *config.Config) *RedisStore {
	return &RedisStore{
		client: redis.NewClient(&redis.Options{
			Addr: cfg.RedisAddr,
		}),
	}
}

// SetStatus writes status to Redis under key "submission:{submission_id}".
// Other services (sandbox-runner, etc.) use the same key to publish updates.
func (rs *RedisStore) SetStatus(ctx context.Context, s Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal status: %w", err)
	}
	return rs.client.Set(ctx, rs.key(s.SubmissionID), data, 0).Err()
}

// GetStatus retrieves the current status for submissionID.
// Returns ErrNotFound when the key does not exist.
func (rs *RedisStore) GetStatus(ctx context.Context, submissionID string) (Status, error) {
	raw, err := rs.client.Get(ctx, rs.key(submissionID)).Result()
	if errors.Is(err, redis.Nil) {
		return Status{}, ErrNotFound
	}
	if err != nil {
		return Status{}, fmt.Errorf("redis get: %w", err)
	}
	var s Status
	if err = json.Unmarshal([]byte(raw), &s); err != nil {
		return Status{}, fmt.Errorf("unmarshal status: %w", err)
	}
	return s, nil
}

// Close releases the Redis connection pool.
func (rs *RedisStore) Close() error {
	return rs.client.Close()
}

func (rs *RedisStore) key(submissionID string) string {
	return "submission:" + submissionID
}
