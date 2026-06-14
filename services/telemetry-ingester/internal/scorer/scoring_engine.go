// Package scorer computes a submission's composite leaderboard score from its
// measured latency, throughput, and correctness.
package scorer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/trading-bench/telemetry-ingester/internal/store"
)

// Scoring weights. The three sum to 1.0 so a flawless submission scores 1.0.
const (
	weightLatency     = 0.40
	weightTPS         = 0.35
	weightCorrectness = 0.25

	// latencyFloorNs is the p99 at/above which latency_score is 0 (1 second);
	// a p99 of 0 scores 1.0.
	latencyFloorNs = 1_000_000_000.0
	// tpsTarget is the throughput at/above which tps_score saturates at 1.0.
	tpsTarget = 10_000.0
	// correctnessGate: below this ratio, the composite is multiplied by the
	// ratio, so fast-but-wrong engines are penalised hard.
	correctnessGate = 0.80
)

// Inputs are the measured quantities the score is derived from.
type Inputs struct {
	WorstP99Ns       int64   // worst (max) p99 across all profiles
	BestTPS          float64 // best (max) throughput across all profiles
	CorrectnessRatio float64 // 0.0–1.0 from the correctness validator
}

// Breakdown is the full, explainable score decomposition. Persisted to the
// Redis "score:{submission_id}" hash and logged at INFO.
type Breakdown struct {
	CompositeScore   float64
	LatencyScore     float64
	TPSScore         float64
	CorrectnessRatio float64
	WorstP99Ns       int64
	BestTPS          float64
	GateApplied      bool
	ScoredAt         string
}

// Scorer reads measured metrics and writes the leaderboard.
type Scorer struct {
	rdb *redis.Client
	db  *store.Timescale
}

// New builds a Scorer with its own Redis client.
func New(redisAddr string, db *store.Timescale) *Scorer {
	return &Scorer{
		rdb: redis.NewClient(&redis.Options{Addr: redisAddr}),
		db:  db,
	}
}

// Score computes and persists the composite score for a completed run.
func (s *Scorer) Score(ctx context.Context, submissionID, runID string) (Breakdown, error) {
	correctness := s.readCorrectness(ctx, submissionID)
	s.logProfiles(ctx, submissionID)

	worstP99, err := s.db.WorstP99(ctx, runID)
	if err != nil {
		return Breakdown{}, err
	}
	bestTPS, err := s.db.BestTPS(ctx, runID)
	if err != nil {
		return Breakdown{}, err
	}

	bd := compute(Inputs{
		WorstP99Ns:       worstP99,
		BestTPS:          bestTPS,
		CorrectnessRatio: correctness,
	})

	slog.Info("════════ COMPOSITE SCORE ════════",
		"submission_id", submissionID,
		"run_id", runID,
		"composite_score", bd.CompositeScore,
		"latency_score", bd.LatencyScore,
		"tps_score", bd.TPSScore,
		"correctness_ratio", bd.CorrectnessRatio,
		"worst_p99_ns", bd.WorstP99Ns,
		"best_tps", bd.BestTPS,
		"correctness_gate_applied", bd.GateApplied,
	)

	if err := s.persist(ctx, submissionID, runID, bd); err != nil {
		return bd, err
	}
	return bd, nil
}

// compute is the pure scoring function (no I/O), kept separate for testing.
func compute(in Inputs) Breakdown {
	latencyScore := clamp(1.0-float64(in.WorstP99Ns)/latencyFloorNs, 0.0, 1.0)
	tpsScore := clamp(in.BestTPS/tpsTarget, 0.0, 1.0)

	composite := weightLatency*latencyScore + weightTPS*tpsScore + weightCorrectness*in.CorrectnessRatio

	gateApplied := in.CorrectnessRatio < correctnessGate
	if gateApplied {
		composite *= in.CorrectnessRatio
	}

	return Breakdown{
		CompositeScore:   composite,
		LatencyScore:     latencyScore,
		TPSScore:         tpsScore,
		CorrectnessRatio: in.CorrectnessRatio,
		WorstP99Ns:       in.WorstP99Ns,
		BestTPS:          in.BestTPS,
		GateApplied:      gateApplied,
		ScoredAt:         time.Now().UTC().Format(time.RFC3339),
	}
}

// ── persistence ───────────────────────────────────────────────────────────

func (s *Scorer) persist(ctx context.Context, submissionID, runID string, bd Breakdown) error {
	// Leaderboard sorted set — gives O(log n) ranked queries for free.
	if err := s.rdb.ZAdd(ctx, "leaderboard", redis.Z{
		Score:  bd.CompositeScore,
		Member: submissionID,
	}).Err(); err != nil {
		return fmt.Errorf("zadd leaderboard: %w", err)
	}

	// Detailed, human-readable breakdown.
	if err := s.rdb.HSet(ctx, "score:"+submissionID, map[string]any{
		"composite_score":   bd.CompositeScore,
		"latency_score":     bd.LatencyScore,
		"tps_score":         bd.TPSScore,
		"correctness_ratio": bd.CorrectnessRatio,
		"p99_ns":            bd.WorstP99Ns,
		"tps_achieved":      bd.BestTPS,
		"scored_at":         bd.ScoredAt,
	}).Err(); err != nil {
		return fmt.Errorf("hset score breakdown: %w", err)
	}

	if err := s.db.UpdateCompositeScore(ctx, runID, bd.CompositeScore); err != nil {
		return err
	}
	return nil
}

// ── redis reads ──────────────────────────────────────────────────────────────

// correctnessRecord mirrors the validator's Result; only the ratio is needed.
type correctnessRecord struct {
	CorrectnessRatio float64 `json:"correctness_ratio"`
}

// readCorrectness fetches the validator's result. A missing/unparseable record
// means the run was never validated; we score it as 0 correctness (which also
// trips the gate) and warn, rather than silently inflating the score.
func (s *Scorer) readCorrectness(ctx context.Context, submissionID string) float64 {
	raw, err := s.rdb.Get(ctx, "correctness:"+submissionID).Result()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			slog.Warn("read correctness key failed", "submission_id", submissionID, "err", err)
		} else {
			slog.Warn("no correctness record — scoring correctness as 0", "submission_id", submissionID)
		}
		return 0.0
	}
	var rec correctnessRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		slog.Warn("unparseable correctness record — scoring correctness as 0", "submission_id", submissionID, "err", err)
		return 0.0
	}
	return rec.CorrectnessRatio
}

// runRecord is the subset of bot-coordinator's RunState we log.
type runRecord struct {
	ProfilesCompleted []string `json:"profiles_completed"`
}

// logProfiles is best-effort context for the score log; never fatal.
func (s *Scorer) logProfiles(ctx context.Context, submissionID string) {
	raw, err := s.rdb.Get(ctx, "run:"+submissionID).Result()
	if err != nil {
		return
	}
	var rec runRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return
	}
	slog.Info("scoring run", "submission_id", submissionID, "profiles_completed", rec.ProfilesCompleted)
}

// Close releases the Redis connection pool.
func (s *Scorer) Close() error { return s.rdb.Close() }

// ── helpers ───────────────────────────────────────────────────────────────────

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
