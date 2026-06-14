package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
	"github.com/trading-bench/sandbox-runner/internal/config"
)

// Status mirrors the document written by upload-api so both services share
// a single Redis key per submission.
type Status struct {
	SubmissionID string `json:"submission_id"`
	Status       string `json:"status"` // queued|building|running|completed|failed
	Message      string `json:"message"`
	HostPort     int    `json:"host_port,omitempty"`
	ContainerID  string `json:"container_id,omitempty"`
}

var ErrNotFound = errors.New("submission not found")

type RedisStore struct {
	client *redis.Client
}

func NewRedisStore(cfg *config.Config) *RedisStore {
	return &RedisStore{
		client: redis.NewClient(&redis.Options{Addr: cfg.RedisAddr}),
	}
}

func (rs *RedisStore) SetStatus(ctx context.Context, s Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	return rs.client.Set(ctx, rs.key(s.SubmissionID), data, 0).Err()
}

func (rs *RedisStore) GetStatus(ctx context.Context, id string) (Status, error) {
	raw, err := rs.client.Get(ctx, rs.key(id)).Result()
	if errors.Is(err, redis.Nil) {
		return Status{}, ErrNotFound
	}
	if err != nil {
		return Status{}, fmt.Errorf("redis get: %w", err)
	}
	var s Status
	if err = json.Unmarshal([]byte(raw), &s); err != nil {
		return Status{}, fmt.Errorf("unmarshal: %w", err)
	}
	return s, nil
}

func (rs *RedisStore) Close() error    { return rs.client.Close() }
func (rs *RedisStore) key(id string) string { return "submission:" + id }
