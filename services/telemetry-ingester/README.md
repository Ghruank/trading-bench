# telemetry-ingester

**Language:** Go

Consumes bot telemetry off Redpanda, persists per-window samples and merged
per-profile summaries to TimescaleDB, and triggers the post-run pipeline
(correctness validation → scoring) when a run is ready.

## Data flow

```
bot-telemetry (Redpanda) ──▶ ingest ──▶ TimescaleDB
                               │           tps_samples, latency_samples
                               │           run_metadata (merged summary on "final")
                               └── merge cumulative HdrHistograms per (submission, profile)

submission-events (Redpanda) ──▶ events ──▶ trigger.OnScoringReady
   (status == "scoring-ready")                 ├── correctness validator (internal/validator)
                                               └── scoring engine       (internal/scorer)
```

## What it does

1. **Consume `bot-telemetry`** (consumer group `telemetry-ingesters`). Each
   message is a `TelemetrySnapshot` (`infra/schemas/telemetry.json`).
2. **Per message:**
   - Resolve `run_id` from Redis `run:{submission_id}` (telemetry carries only
     `submission_id` + `profile_type`; rows are keyed by `run_id`). Falls back
     to the submission id if the run key is absent.
   - Decode `histogram_b64` (HdrHistogram **V2** bytes from the Rust crate) and
     merge it into the per-`(submission_id, profile_type)` accumulator.
   - Insert one `tps_samples` row `(run_id, now(), tps_achieved)`.
   - Insert three `latency_samples` rows for `p50_ns`/`p90_ns`/`p99_ns`, using
     the existing schema's columns (`bot_id` = `worker_id`, `order_type` =
     `"p50"|"p90"|"p99"`).
3. **On a `final` snapshot:** read merged `p50/p90/p99` off the accumulator,
   upsert a summary into `run_metadata`, and log the merged percentiles
   prominently.
4. **On a `scoring-ready` event** (`submission-events`, group
   `telemetry-ingesters-events`): run the correctness validator
   (`internal/validator`), then the scoring engine (`internal/scorer`).

## Correctness validation

On `scoring-ready`, `internal/validator` verifies the contestant engine's fills:

1. Read the order log from Redis `orderlog:{submission_id}` (a list the bots
   `RPUSH` in send order; entries `{order_id, type, side, price, quantity,
   sent_at_ns}` — *written by bot-worker in Task 4*).
2. Replay the same sequence through the reference engine (`reference-engine`
   binary, stdin/stdout newline-delimited tagged JSON). The engine works in
   integer ticks, so fractional prices/quantities are scaled by `priceScale`
   (1e6) on the way in and unscaled on the way out.
3. Read the contestant's fills from Redis `fills:{submission_id}` (also bot-worker
   Task 4).
4. For each reference fill, find an unconsumed contestant fill matching
   `maker_order_id`, `taker_order_id`, price within 0.001%, and exact quantity.
   `correctness_ratio = (matched − phantom) / reference_fills`, clamped to [0,1].
   Edge cases: empty order log → 0.5 (can't validate); missing `fills` key
   (no `/fills` endpoint) → 0.5; no reference fills and no contestant fills → 1.0.
5. Write Redis `correctness:{submission_id}` =
   `{correctness_ratio, reference_fill_count, matched_fills, phantom_fills, validated_at}`.
6. `UPDATE run_metadata SET correctness_ratio = ? WHERE submission_id = ?`.

## Scoring

After validation, `internal/scorer` computes the composite leaderboard score:

```
latency_score = clamp(1 - worst_p99_ns / 1e9, 0, 1)   # worst p99 across profiles
tps_score     = clamp(best_tps / 10_000, 0, 1)         # best tps across profiles
score = 0.40*latency_score + 0.35*tps_score + 0.25*correctness_ratio
if correctness_ratio < 0.80: score *= correctness_ratio   # fast-but-wrong gate
```

- Worst p99 = `MAX(latency_ns) WHERE order_type='p99'`, best TPS = `MAX(tps)` —
  both from TimescaleDB for the run.
- Correctness comes from Redis `correctness:{submission_id}`; a missing record
  scores correctness as 0 (and trips the gate) rather than inflating the score.
- Writes the leaderboard sorted set `ZADD leaderboard {score} {submission_id}`,
  the breakdown hash `score:{submission_id}`, and `run_metadata.composite_score`.
- The full breakdown is logged at INFO.

**Reference engine dependency:** the validator execs the `reference-engine`
binary at `REFERENCE_ENGINE_BIN`. For local dev, build it with
`cargo build --release --manifest-path services/reference-engine/Cargo.toml`
and point the env var at `services/reference-engine/target/release/reference-engine`.
The current Go-only image does not bundle it (the Rust source is outside this
build context); bundling via a shared image or bind-mount is a deployment
follow-up. The validator logs and returns an error if the binary is unavailable.

## HdrHistogram interop

bot-worker (Rust) ships V2-serialized histograms; the Go port can't read that
wire format, so `internal/hdrcodec` parses the V2 header + ZigZag-LEB128 counts
and rebuilds a `hdrhistogram-go` histogram by index. Bounds match bot-worker:
1 ns – 60 s, 3 significant figures.

**Caveat:** the wire histogram is cumulative *per bot* with no per-bot identity,
so merging every snapshot over-counts. The merged summary percentiles are an
aggregate approximation; the per-window `tps_samples` / `latency_samples` rows
(taken straight from each message) are exact.

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `localhost:9092` | Comma-separated broker list |
| `TIMESCALE_DSN` | `postgres://bench:bench@localhost:5432/benchmarks` | pgx DSN |
| `REDIS_ADDR` | `localhost:6379` | Redis address for run-id lookup + correctness I/O |
| `REFERENCE_ENGINE_BIN` | `reference-engine` | Path to the reference-engine binary the validator drives |

## TimescaleDB tables

Created in `infra/timescaledb/init.sql`. The ingester idempotently `ALTER`s the
merged-percentile columns onto `run_metadata` at boot, so it also works against
pre-existing volumes.

## Run / test

```bash
go run ./cmd/ingester
go test ./...
```
