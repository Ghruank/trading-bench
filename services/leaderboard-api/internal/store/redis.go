// Package store provides Redis and TimescaleDB access for leaderboard-api.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis wraps a go-redis client with the leaderboard reads this service needs.
type Redis struct {
	client *redis.Client
}

// NewRedis connects to Redis at addr.
func NewRedis(addr string) *Redis {
	return &Redis{client: redis.NewClient(&redis.Options{Addr: addr})}
}

// EnableKeyspaceNotifications turns on keyspace + keyevent notifications for
// sorted-set commands (KEz), so we can watch the "leaderboard" ZSET for changes.
func (r *Redis) EnableKeyspaceNotifications(ctx context.Context) error {
	if err := r.client.ConfigSet(ctx, "notify-keyspace-events", "KEz").Err(); err != nil {
		return fmt.Errorf("enable keyspace notifications: %w", err)
	}
	return nil
}

// RawScore is a leaderboard row before contestant/profile enrichment.
type RawScore struct {
	SubmissionID   string
	CompositeScore float64
	Hash           map[string]string // HGETALL score:{id}
	Status         string            // from submission:{id}
}

// TopN returns the top-n leaderboard rows (highest composite score first),
// fetching each row's score hash and submission status in a single pipeline.
func (r *Redis) TopN(ctx context.Context, n int64) ([]RawScore, error) {
	zs, err := r.client.ZRevRangeWithScores(ctx, "leaderboard", 0, n-1).Result()
	if err != nil {
		return nil, fmt.Errorf("zrevrange leaderboard: %w", err)
	}

	pipe := r.client.Pipeline()
	hashCmds := make([]*redis.MapStringStringCmd, len(zs))
	subCmds := make([]*redis.StringCmd, len(zs))
	for i, z := range zs {
		id, _ := z.Member.(string)
		hashCmds[i] = pipe.HGetAll(ctx, "score:"+id)
		subCmds[i] = pipe.Get(ctx, "submission:"+id)
	}
	// redis.Nil bubbles up here when a submission:{id} GET misses; that is
	// expected, so only non-Nil errors are fatal. Per-command results below
	// are read individually.
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	out := make([]RawScore, len(zs))
	for i, z := range zs {
		id, _ := z.Member.(string)
		hash, _ := hashCmds[i].Result()
		out[i] = RawScore{
			SubmissionID:   id,
			CompositeScore: z.Score,
			Hash:           hash,
			Status:         statusFromJSON(subCmds[i].Val()),
		}
	}
	return out, nil
}

// ScoreHash returns the raw "score:{id}" hash (empty map if absent).
func (r *Redis) ScoreHash(ctx context.Context, submissionID string) (map[string]string, error) {
	h, err := r.client.HGetAll(ctx, "score:"+submissionID).Result()
	if err != nil {
		return nil, fmt.Errorf("hgetall score: %w", err)
	}
	return h, nil
}

// Correctness returns the raw "correctness:{id}" JSON (nil if absent).
func (r *Redis) Correctness(ctx context.Context, submissionID string) (json.RawMessage, error) {
	raw, err := r.client.Get(ctx, "correctness:"+submissionID).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get correctness: %w", err)
	}
	return json.RawMessage(raw), nil
}

// SubmissionStatus returns the status from "submission:{id}" and whether the
// key exists.
func (r *Redis) SubmissionStatus(ctx context.Context, submissionID string) (status string, found bool, err error) {
	raw, err := r.client.Get(ctx, "submission:"+submissionID).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get submission: %w", err)
	}
	return statusFromJSON(raw), true, nil
}

// WatchLeaderboard returns a channel that fires (coalesced) whenever the
// "leaderboard" ZSET changes, via Redis keyspace notifications. The pattern is
// db-agnostic (`@*`). Runs until ctx is cancelled.
func (r *Redis) WatchLeaderboard(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		pubsub := r.client.PSubscribe(ctx, "__keyspace@*__:leaderboard")
		defer pubsub.Close()
		ch := pubsub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
				// Coalesce bursts: a full buffer already signals "rebuild".
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

// Ping verifies connectivity, retrying until ctx is cancelled.
func (r *Redis) Ping(ctx context.Context) error {
	var last error
	for i := 0; i < 30; i++ {
		if err := r.client.Ping(ctx).Err(); err == nil {
			return nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return last
}

// Close releases the connection pool.
func (r *Redis) Close() error { return r.client.Close() }

// ── helpers ───────────────────────────────────────────────────────────────────

// statusFromJSON extracts the "status" field from a submission:{id} record.
func statusFromJSON(raw string) string {
	if raw == "" {
		return ""
	}
	var s struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal([]byte(raw), &s)
	return s.Status
}

// ParseFloat parses a hash field to float64, defaulting to 0.
func ParseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// ParseInt parses a hash field to int64, defaulting to 0.
func ParseInt(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}
