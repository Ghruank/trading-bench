package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/trading-bench/leaderboard-api/internal/model"
)

// Timescale wraps a pgx pool for the drill-down profile query.
type Timescale struct {
	pool *pgxpool.Pool
}

// NewTimescale connects to TimescaleDB, retrying until reachable or ctx done.
func NewTimescale(ctx context.Context, dsn string) (*Timescale, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	var last error
	for i := 0; i < 30; i++ {
		if err := pool.Ping(ctx); err == nil {
			return &Timescale{pool: pool}, nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	pool.Close()
	return nil, fmt.Errorf("timescaledb unreachable: %w", last)
}

// ProfileResults returns the per-profile latency/throughput summary for a
// submission's most recent run.
//
// SCHEMA NOTE: latency_samples / tps_samples are keyed only by run_id — they do
// NOT carry profile_type, so the spec's `GROUP BY profile_type` over those
// tables is impossible today. The only profile-tagged latency is run_metadata's
// merged_p{50,90,99}_ns, and run_metadata holds one row per run (the last
// profile processed wins). We therefore return that single profile's merged
// latencies plus the run-level average TPS. Producing true steady/stepup/spike
// breakdowns requires adding a profile_type column to the sample tables (a
// telemetry-ingester change).
func (t *Timescale) ProfileResults(ctx context.Context, submissionID string) (map[string]model.ProfileResult, error) {
	var (
		runID       string
		profileType *string
		p50, p90    *int64
		p99         *int64
	)
	err := t.pool.QueryRow(ctx,
		`SELECT run_id, profile_type, merged_p50_ns, merged_p90_ns, merged_p99_ns
		   FROM run_metadata
		  WHERE submission_id = $1
		  ORDER BY started_at DESC NULLS LAST
		  LIMIT 1`,
		submissionID).Scan(&runID, &profileType, &p50, &p90, &p99)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]model.ProfileResult{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query run_metadata: %w", err)
	}

	var avgTPS float64
	if err := t.pool.QueryRow(ctx,
		`SELECT COALESCE(AVG(tps), 0) FROM tps_samples WHERE run_id = $1`,
		runID).Scan(&avgTPS); err != nil {
		return nil, fmt.Errorf("query tps_samples: %w", err)
	}

	results := map[string]model.ProfileResult{}
	if profileType != nil && *profileType != "" {
		results[*profileType] = model.ProfileResult{
			P50Ns: deref(p50),
			P90Ns: deref(p90),
			P99Ns: deref(p99),
			TPS:   avgTPS,
		}
	}
	return results, nil
}

// Close releases the pool.
func (t *Timescale) Close() { t.pool.Close() }

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
