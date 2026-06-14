// Package cache holds the in-memory submission_id → contestant_id map.
//
// contestant_id is not persisted in the Redis "submission:{id}" record — it
// only travels on the "submission-events" Kafka topic. The events consumer
// populates this cache as it reads the topic so the leaderboard and drill-down
// can attribute rows to a contestant.
package cache

import "sync"

// Contestants is a concurrency-safe submission_id → contestant_id map.
type Contestants struct {
	mu sync.RWMutex
	m  map[string]string
}

// New returns an empty cache.
func New() *Contestants {
	return &Contestants{m: make(map[string]string)}
}

// Set records the contestant for a submission (ignores empty values).
func (c *Contestants) Set(submissionID, contestantID string) {
	if submissionID == "" || contestantID == "" {
		return
	}
	c.mu.Lock()
	c.m[submissionID] = contestantID
	c.mu.Unlock()
}

// Get returns the contestant for a submission, or "" if unknown.
func (c *Contestants) Get(submissionID string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.m[submissionID]
}
