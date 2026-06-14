package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/redis/go-redis/v9"
)

// RunResolver maps a submission_id to its benchmark run_id by reading the
// "run:{submission_id}" key bot-coordinator writes. Telemetry messages carry
// only submission_id + profile_type, but TimescaleDB rows are keyed by run_id,
// so this lookup bridges the two. Results are cached for the process lifetime.
type RunResolver struct {
	rdb   *redis.Client
	mu    sync.Mutex
	cache map[string]string
}

// runState is the subset of bot-coordinator's RunState we need.
type runState struct {
	RunID string `json:"run_id"`
}

// NewRunResolver builds a resolver against the given Redis address.
func NewRunResolver(addr string) *RunResolver {
	return &RunResolver{
		rdb:   redis.NewClient(&redis.Options{Addr: addr}),
		cache: make(map[string]string),
	}
}

// RunID returns the run_id for a submission. If the run key is missing or
// unparseable it falls back to the submission_id itself (and does not cache
// the fallback), so rows are still attributable and a later lookup can succeed.
func (r *RunResolver) RunID(ctx context.Context, submissionID string) string {
	r.mu.Lock()
	if id, ok := r.cache[submissionID]; ok {
		r.mu.Unlock()
		return id
	}
	r.mu.Unlock()

	raw, err := r.rdb.Get(ctx, "run:"+submissionID).Result()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			// Transient Redis error: fall back without caching.
		}
		return submissionID
	}

	var rs runState
	if err := json.Unmarshal([]byte(raw), &rs); err != nil || rs.RunID == "" {
		return submissionID
	}

	r.mu.Lock()
	r.cache[submissionID] = rs.RunID
	r.mu.Unlock()
	return rs.RunID
}

// Close releases the Redis connection pool.
func (r *RunResolver) Close() error { return r.rdb.Close() }
