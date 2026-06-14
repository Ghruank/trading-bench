// Package model holds the JSON wire types served over REST and WebSocket.
package model

import "encoding/json"

// LeaderboardEntry is one ranked row of the leaderboard, assembled from the
// Redis "leaderboard" ZSET + "score:{id}" hash + "submission:{id}" record.
type LeaderboardEntry struct {
	Rank             int     `json:"rank"`
	SubmissionID     string  `json:"submission_id"`
	ContestantID     string  `json:"contestant_id"`
	CompositeScore   float64 `json:"composite_score"`
	LatencyScore     float64 `json:"latency_score"`
	TPSScore         float64 `json:"tps_score"`
	CorrectnessRatio float64 `json:"correctness_ratio"`
	P99Ns            int64   `json:"p99_ns"`
	TPSAchieved      float64 `json:"tps_achieved"`
	Status           string  `json:"status"`
}

// ProfileResult is the latency/throughput summary for one load profile.
type ProfileResult struct {
	P50Ns int64   `json:"p50_ns"`
	P90Ns int64   `json:"p90_ns"`
	P99Ns int64   `json:"p99_ns"`
	TPS   float64 `json:"tps"`
}

// SubmissionDetail is the full drill-down for one submission.
type SubmissionDetail struct {
	SubmissionID      string                   `json:"submission_id"`
	ContestantID      string                   `json:"contestant_id"`
	Status            string                   `json:"status"`
	ScoreBreakdown    map[string]string        `json:"score_breakdown"`    // raw HGETALL score:{id}
	CorrectnessDetail json.RawMessage          `json:"correctness_detail"` // raw GET correctness:{id} (or null)
	ProfileResults    map[string]ProfileResult `json:"profile_results"`
}

// ── WebSocket frames ──────────────────────────────────────────────────────────
//
// Every WS frame is a tagged envelope so a single socket can multiplex the
// leaderboard snapshot and status updates. (The REST endpoint returns the bare
// entry array; the WS wraps it in a "leaderboard" frame.)

// LeaderboardFrame carries a full top-N snapshot.
type LeaderboardFrame struct {
	Type string             `json:"type"` // always "leaderboard"
	Data []LeaderboardEntry `json:"data"`
}

// StatusUpdate is pushed when a submission's lifecycle status changes.
type StatusUpdate struct {
	Type         string `json:"type"` // always "status_update"
	SubmissionID string `json:"submission_id"`
	Status       string `json:"status"`
	Message      string `json:"message"`
}
