// Package trigger fires the post-run pipeline when a submission is ready to be
// scored: first the correctness validator, then the scoring engine.
package trigger

import (
	"context"
	"log/slog"

	"github.com/trading-bench/telemetry-ingester/internal/scorer"
	"github.com/trading-bench/telemetry-ingester/internal/validator"
)

// Pipeline runs the validate-then-score sequence for a completed run. The
// validate→score ordering is load-bearing: scoring reads the correctness_ratio
// the validator produces.
type Pipeline struct {
	validator *validator.Validator
	scorer    *scorer.Scorer
}

// New constructs a Pipeline driving the given validator and scorer.
func New(v *validator.Validator, s *scorer.Scorer) *Pipeline {
	return &Pipeline{validator: v, scorer: s}
}

// OnScoringReady is invoked once per "scoring-ready" event.
func (p *Pipeline) OnScoringReady(ctx context.Context, submissionID, runID string) {
	slog.Info("scoring-ready received — starting post-run pipeline",
		"submission_id", submissionID, "run_id", runID)

	if err := p.runCorrectnessValidator(ctx, submissionID, runID); err != nil {
		slog.Error("correctness validation failed — skipping scoring",
			"submission_id", submissionID, "run_id", runID, "err", err)
		return
	}
	if err := p.runScoringEngine(ctx, submissionID, runID); err != nil {
		slog.Error("scoring failed",
			"submission_id", submissionID, "run_id", runID, "err", err)
	}
}

// runCorrectnessValidator triggers the correctness validator (Task 2): replay
// the captured order log through the reference engine and write a
// correctness_ratio to Redis and run_metadata.
func (p *Pipeline) runCorrectnessValidator(ctx context.Context, submissionID, runID string) error {
	_, err := p.validator.Validate(ctx, submissionID)
	return err
}

// runScoringEngine triggers the scoring engine (Task 3): combine worst p99,
// best TPS and correctness_ratio into a composite score, update the leaderboard
// and persist the breakdown.
func (p *Pipeline) runScoringEngine(ctx context.Context, submissionID, runID string) error {
	_, err := p.scorer.Score(ctx, submissionID, runID)
	return err
}
