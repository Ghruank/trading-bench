-- TimescaleDB schema for trading-bench.
-- This file is executed once when the container is first created.

CREATE EXTENSION IF NOT EXISTS timescaledb;

-- ---------------------------------------------------------------------------
-- latency_samples
-- One row per order round-trip measured by a bot worker.
-- ---------------------------------------------------------------------------
CREATE TABLE latency_samples (
    run_id      TEXT        NOT NULL,
    timestamp   TIMESTAMPTZ NOT NULL,
    bot_id      TEXT        NOT NULL,
    latency_ns  BIGINT      NOT NULL CHECK (latency_ns >= 0),
    order_type  TEXT        NOT NULL
);

SELECT create_hypertable('latency_samples', 'timestamp');

CREATE INDEX ON latency_samples (run_id, timestamp DESC);
CREATE INDEX ON latency_samples (bot_id,  timestamp DESC);

-- ---------------------------------------------------------------------------
-- tps_samples
-- Throughput snapshots aggregated per run at regular intervals.
-- ---------------------------------------------------------------------------
CREATE TABLE tps_samples (
    run_id     TEXT             NOT NULL,
    timestamp  TIMESTAMPTZ      NOT NULL,
    tps        DOUBLE PRECISION NOT NULL CHECK (tps >= 0)
);

SELECT create_hypertable('tps_samples', 'timestamp');

CREATE INDEX ON tps_samples (run_id, timestamp DESC);

-- ---------------------------------------------------------------------------
-- run_metadata
-- One row per benchmark run; updated as the run progresses.
-- ---------------------------------------------------------------------------
CREATE TABLE run_metadata (
    run_id          TEXT             PRIMARY KEY,
    submission_id   TEXT             NOT NULL,
    status          TEXT             NOT NULL DEFAULT 'pending'
                                     CHECK (status IN ('pending','running','completed','failed')),
    started_at      TIMESTAMPTZ,
    composite_score DOUBLE PRECISION,
    -- Merged per-profile latency summary written by telemetry-ingester on the
    -- "final" snapshot of each profile. One row per run (PK), so the last
    -- profile processed wins; every profile's merged result is also logged.
    -- telemetry-ingester ALTERs these in idempotently at boot for existing
    -- volumes, so keep the two definitions in sync.
    profile_type    TEXT,
    merged_p50_ns   BIGINT,
    merged_p90_ns   BIGINT,
    merged_p99_ns   BIGINT,
    -- Set by the correctness validator after a run is scored-ready.
    correctness_ratio DOUBLE PRECISION
);
