# leaderboard-api

**Language:** Go

Serves the leaderboard to the frontend over REST + WebSocket, reading scores
from Redis, drill-down detail from Redis + TimescaleDB, and live updates from
Redis keyspace notifications and the `submission-events` Kafka topic.

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/leaderboard` | Top-50 snapshot (bare JSON array) |
| GET | `/ws/leaderboard` | WebSocket: snapshot on connect + live frames |
| GET | `/api/v1/submission/{id}` | Full drill-down for one submission |
| GET | `/health` | `{"status":"ok"}` |

### `GET /api/v1/leaderboard`
`ZREVRANGE leaderboard 0 49 WITHSCORES`, then for each member (pipelined)
`HGETALL score:{id}` and `GET submission:{id}` → ranked array of entries
(`rank, submission_id, contestant_id, composite_score, latency_score,
tps_score, correctness_ratio, p99_ns, tps_achieved, status`).

### `GET /ws/leaderboard`
Every frame is a tagged envelope so one socket can multiplex two message kinds:
- `{"type":"leaderboard","data":[ ...entries... ]}` — sent on connect and again
  whenever the `leaderboard` ZSET changes (Redis keyspace notifications →
  recompute top-50 → broadcast to all clients).
- `{"type":"status_update","submission_id":...,"status":...,"message":...}` —
  pushed on each live status change read from `submission-events`.

(The REST endpoint returns the bare array per the original contract; the WS
wraps it in a `leaderboard` frame so clients can demux.)

### `GET /api/v1/submission/{id}`
`{submission_id, contestant_id, status, score_breakdown (raw HGETALL score:{id}),
correctness_detail (raw correctness:{id}), profile_results}`. Returns 404 when no
data source references the id.

## Design notes / known limitations

- **contestant_id** is not stored in the Redis `submission:{id}` record — it
  only travels on `submission-events`. The events consumer therefore maintains
  an in-memory `submission_id → contestant_id` cache (rebuilt from the topic on
  every start, via a unique consumer group reading from the beginning).
  Submissions that never went through upload-api (e.g. manual `run-benchmark`
  injections) have an empty `contestant_id`.
- **profile_results** can only return the *last* profile's latencies. The spec's
  `GROUP BY profile_type` isn't possible: `latency_samples` / `tps_samples` carry
  only `run_id`, not `profile_type`. The single profile-tagged latency available
  is `run_metadata.merged_p{50,90,99}_ns` (one row per run, last profile wins),
  and TPS is the run-level average. True steady/stepup/spike breakdown needs a
  `profile_type` column added to the sample tables (a telemetry-ingester change).

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `redpanda:9092` | Comma-separated brokers |
| `REDIS_ADDR` | `redis:6379` | Redis address |
| `TIMESCALE_DSN` | `postgres://bench:bench@timescaledb:5432/benchmarks` | pgx DSN |
| `PORT` | `8090` | HTTP listen port |
| `CORS_ORIGIN` | `http://localhost:5173` | Allowed browser origin (REST header + WS origin check) |

On startup the service runs `CONFIG SET notify-keyspace-events KEz` so it can
watch the `leaderboard` ZSET.

## Run / test

```bash
go run ./cmd/server
go test ./...
```
