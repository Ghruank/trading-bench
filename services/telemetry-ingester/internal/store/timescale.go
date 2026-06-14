// Package store handles persistence: TimescaleDB writes and Redis run-id lookups.
package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Timescale wraps a pgx connection pool with the ingester's typed writes.
type Timescale struct {
	pool *pgxpool.Pool
}

// NewTimescale connects to TimescaleDB, retrying until the server is reachable
// or ctx is cancelled (TimescaleDB is often still starting when we boot).
func NewTimescale(ctx context.Context, dsn string) (*Timescale, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < 30; attempt++ {
		if err := pool.Ping(ctx); err == nil {
			return &Timescale{pool: pool}, nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	pool.Close()
	return nil, fmt.Errorf("timescaledb unreachable after retries: %w", lastErr)
}

// Migrate adds the merged-percentile columns the ingester writes onto the
// run_metadata table created by infra/timescaledb/init.sql. Idempotent, so it
// is safe to run on every boot and against pre-existing volumes.
func (t *Timescale) Migrate(ctx context.Context) error {
	stmts := []string{
		`ALTER TABLE run_metadata ADD COLUMN IF NOT EXISTS profile_type   TEXT`,
		`ALTER TABLE run_metadata ADD COLUMN IF NOT EXISTS merged_p50_ns  BIGINT`,
		`ALTER TABLE run_metadata ADD COLUMN IF NOT EXISTS merged_p90_ns  BIGINT`,
		`ALTER TABLE run_metadata ADD COLUMN IF NOT EXISTS merged_p99_ns  BIGINT`,
		`ALTER TABLE run_metadata ADD COLUMN IF NOT EXISTS correctness_ratio DOUBLE PRECISION`,
	}
	for _, s := range stmts {
		if _, err := t.pool.Exec(ctx, s); err != nil {
			return fmt.Errorf("migrate %q: %w", s, err)
		}
	}
	return nil
}

// InsertTPS records one throughput sample for a run.
func (t *Timescale) InsertTPS(ctx context.Context, runID string, tps float64) error {
	_, err := t.pool.Exec(ctx,
		`INSERT INTO tps_samples (run_id, timestamp, tps) VALUES ($1, now(), $2)`,
		runID, tps)
	if err != nil {
		return fmt.Errorf("insert tps_samples: %w", err)
	}
	return nil
}

// LatencyPoint is one labelled percentile value to persist.
type LatencyPoint struct {
	Label     string // "p50" | "p90" | "p99"
	LatencyNs int64
}

// InsertLatencies writes one latency_samples row per point in a single batch.
// The bot_id column carries the worker_id, and order_type carries the
// percentile label, reusing the existing schema's columns.
func (t *Timescale) InsertLatencies(ctx context.Context, runID, workerID string, points []LatencyPoint) error {
	batch := &pgx.Batch{}
	for _, p := range points {
		batch.Queue(
			`INSERT INTO latency_samples (run_id, timestamp, bot_id, latency_ns, order_type)
			 VALUES ($1, now(), $2, $3, $4)`,
			runID, workerID, p.LatencyNs, p.Label)
	}
	br := t.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range points {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("insert latency_samples: %w", err)
		}
	}
	return nil
}

// UpsertRunSummary writes the merged per-profile percentiles for a run and
// marks it completed. run_metadata is keyed by run_id, so successive profiles
// of the same run update the same row (the last profile processed wins); every
// profile's merged result is also logged prominently by the caller.
func (t *Timescale) UpsertRunSummary(ctx context.Context, runID, submissionID, profileType string, p50, p90, p99 int64) error {
	_, err := t.pool.Exec(ctx,
		`INSERT INTO run_metadata
		   (run_id, submission_id, status, started_at, profile_type, merged_p50_ns, merged_p90_ns, merged_p99_ns)
		 VALUES ($1, $2, 'completed', now(), $3, $4, $5, $6)
		 ON CONFLICT (run_id) DO UPDATE SET
		   status        = 'completed',
		   profile_type  = EXCLUDED.profile_type,
		   merged_p50_ns = EXCLUDED.merged_p50_ns,
		   merged_p90_ns = EXCLUDED.merged_p90_ns,
		   merged_p99_ns = EXCLUDED.merged_p99_ns`,
		runID, submissionID, profileType, p50, p90, p99)
	if err != nil {
		return fmt.Errorf("upsert run_metadata: %w", err)
	}
	return nil
}

// WorstP99 returns the highest p99 latency (ns) observed across every profile
// of a run — the worst tail the contestant exhibited. Returns 0 when the run
// has no p99 samples.
func (t *Timescale) WorstP99(ctx context.Context, runID string) (int64, error) {
	var p99 int64
	err := t.pool.QueryRow(ctx,
		`SELECT COALESCE(MAX(latency_ns), 0) FROM latency_samples
		 WHERE run_id = $1 AND order_type = 'p99'`,
		runID).Scan(&p99)
	if err != nil {
		return 0, fmt.Errorf("query worst p99: %w", err)
	}
	return p99, nil
}

// BestTPS returns the highest throughput (orders/sec) observed across every
// profile of a run. Returns 0 when the run has no throughput samples.
func (t *Timescale) BestTPS(ctx context.Context, runID string) (float64, error) {
	var tps float64
	err := t.pool.QueryRow(ctx,
		`SELECT COALESCE(MAX(tps), 0) FROM tps_samples WHERE run_id = $1`,
		runID).Scan(&tps)
	if err != nil {
		return 0, fmt.Errorf("query best tps: %w", err)
	}
	return tps, nil
}

// UpdateCompositeScore sets the final composite_score for a run.
func (t *Timescale) UpdateCompositeScore(ctx context.Context, runID string, score float64) error {
	_, err := t.pool.Exec(ctx,
		`UPDATE run_metadata SET composite_score = $1 WHERE run_id = $2`,
		score, runID)
	if err != nil {
		return fmt.Errorf("update composite_score: %w", err)
	}
	return nil
}

// UpdateCorrectness sets correctness_ratio on every run_metadata row for a
// submission. A run row may not exist yet (telemetry-ingester creates it on the
// first "final" snapshot), in which case this updates nothing — that is fine.
func (t *Timescale) UpdateCorrectness(ctx context.Context, submissionID string, ratio float64) error {
	_, err := t.pool.Exec(ctx,
		`UPDATE run_metadata SET correctness_ratio = $1 WHERE submission_id = $2`,
		ratio, submissionID)
	if err != nil {
		return fmt.Errorf("update correctness_ratio: %w", err)
	}
	return nil
}

// Close releases the connection pool.
func (t *Timescale) Close() { t.pool.Close() }
