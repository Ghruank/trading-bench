# bot-worker

**Language:** Rust + Tokio  
**Role:** High-throughput load bot that sends synthetic order flow to a sandboxed matching engine and publishes raw telemetry.

## Responsibilities

- Consume a scenario shard from `bench.scenarios` (published by `bot-coordinator`).
- Connect to the target engine endpoint over TCP (FIX, binary protocol, or plain JSON — protocol determined by the shard config).
- Generate and send orders according to the shard's rate, symbol, and participant distribution using Tokio async tasks.
- Measure per-order latency (submit → ack), throughput (orders/sec), and fill rate.
- Publish raw telemetry events to Redpanda (`bench.telemetry`) in a compact binary format (Protobuf/MessagePack).
- Send periodic heartbeats to `bench.worker-ack` so `bot-coordinator` tracks liveness.
- Support graceful shutdown on SIGTERM, flushing any buffered telemetry before exit.

## Performance Targets

| Metric | Target |
|---|---|
| Throughput per worker | ≥ 50 000 orders/sec |
| P99 message latency | < 1 ms (local network) |
| Memory footprint | < 128 MiB per worker |

## Telemetry Event Schema (Protobuf)

```protobuf
message OrderEvent {
  string run_id       = 1;
  string worker_id    = 2;
  string symbol       = 3;
  int64  submitted_ns = 4;  // epoch nanoseconds
  int64  acked_ns     = 5;
  bool   filled       = 6;
  double fill_price   = 7;
  int64  fill_qty     = 8;
}
```

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `localhost:9092` | Broker list |
| `WORKER_ID` | hostname | Unique worker identifier |
| `TELEMETRY_BATCH_SIZE` | `1000` | Events per Redpanda produce batch |
| `HEARTBEAT_INTERVAL_MS` | `1000` | Coordinator heartbeat frequency |

## Local Dev

```bash
cargo run --bin worker
```
