// Package service assembles leaderboard snapshots and submission drill-downs
// from the Redis and TimescaleDB stores plus the contestant cache.
package service

import (
	"context"
	"encoding/json"

	"github.com/trading-bench/leaderboard-api/internal/cache"
	"github.com/trading-bench/leaderboard-api/internal/model"
	"github.com/trading-bench/leaderboard-api/internal/store"
)

// TopLimit is how many leaderboard rows the snapshot includes.
const TopLimit = 50

// Service composes the data sources behind the HTTP/WS handlers.
type Service struct {
	redis     *store.Redis
	timescale *store.Timescale
	cache     *cache.Contestants
}

// New builds a Service.
func New(r *store.Redis, ts *store.Timescale, c *cache.Contestants) *Service {
	return &Service{redis: r, timescale: ts, cache: c}
}

// Snapshot builds the current top-50 leaderboard.
func (s *Service) Snapshot(ctx context.Context) ([]model.LeaderboardEntry, error) {
	rows, err := s.redis.TopN(ctx, TopLimit)
	if err != nil {
		return nil, err
	}
	entries := make([]model.LeaderboardEntry, len(rows))
	for i, row := range rows {
		entries[i] = model.LeaderboardEntry{
			Rank:             i + 1,
			SubmissionID:     row.SubmissionID,
			ContestantID:     s.cache.Get(row.SubmissionID),
			CompositeScore:   row.CompositeScore,
			LatencyScore:     store.ParseFloat(row.Hash["latency_score"]),
			TPSScore:         store.ParseFloat(row.Hash["tps_score"]),
			CorrectnessRatio: store.ParseFloat(row.Hash["correctness_ratio"]),
			P99Ns:            store.ParseInt(row.Hash["p99_ns"]),
			TPSAchieved:      store.ParseFloat(row.Hash["tps_achieved"]),
			Status:           row.Status,
		}
	}
	return entries, nil
}

// SnapshotFrame returns the marshaled "leaderboard" WebSocket frame for the
// current top-50 — used for both a client's initial send and change broadcasts.
func (s *Service) SnapshotFrame(ctx context.Context) ([]byte, error) {
	entries, err := s.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(model.LeaderboardFrame{Type: "leaderboard", Data: entries})
}

// Detail builds the full drill-down for one submission. found is false when the
// submission is unknown to every data source.
func (s *Service) Detail(ctx context.Context, submissionID string) (*model.SubmissionDetail, bool, error) {
	status, statusFound, err := s.redis.SubmissionStatus(ctx, submissionID)
	if err != nil {
		return nil, false, err
	}
	scoreHash, err := s.redis.ScoreHash(ctx, submissionID)
	if err != nil {
		return nil, false, err
	}
	correctness, err := s.redis.Correctness(ctx, submissionID)
	if err != nil {
		return nil, false, err
	}
	profiles, err := s.timescale.ProfileResults(ctx, submissionID)
	if err != nil {
		return nil, false, err
	}

	// Treat as unknown only when nothing anywhere references this submission.
	if !statusFound && len(scoreHash) == 0 && correctness == nil && len(profiles) == 0 {
		return nil, false, nil
	}

	return &model.SubmissionDetail{
		SubmissionID:      submissionID,
		ContestantID:      s.cache.Get(submissionID),
		Status:            status,
		ScoreBreakdown:    scoreHash,
		CorrectnessDetail: correctness,
		ProfileResults:    profiles,
	}, true, nil
}
