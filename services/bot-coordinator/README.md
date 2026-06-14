# bot-coordinator

**Language:** Rust  
**Role:** Orchestrates the bot fleet by publishing load scenarios to Redpanda and tracking run-level state.

## Responsibilities

- Receive a "benchmark started" event from `sandbox-runner` containing the engine endpoint and run configuration.
- Compute a load scenario: order rate, symbol universe, participant distribution, ramp-up curve, total duration.
- Publish scenario shards to a Redpanda topic so `bot-worker` instances consume and execute their slice.
- Maintain a global view of the run: workers registered, messages acknowledged, progress percentage.
- Detect stalled or dead workers and reissue their shards to healthy workers.
- Publish a "run complete" event when all shards are done or the wall-clock deadline is reached.
- Expose an internal gRPC API so an operator can pause, cancel, or adjust a live run.

## Redpanda Topics

| Topic | Direction | Description |
|---|---|---|
| `bench.scenarios` | produce | Load scenario shards for workers |
| `bench.worker-ack` | consume | Worker heartbeats and shard completion |
| `bench.lifecycle` | consume/produce | Engine lifecycle events |

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `localhost:9092` | Broker list |
| `DEFAULT_ORDER_RATE` | `10000` | Orders/sec across the fleet |
| `DEFAULT_DURATION_SECS` | `300` | Benchmark wall-clock duration |
| `GRPC_PORT` | `9000` | Control plane port |

## Local Dev

```bash
cargo run --bin coordinator
```
