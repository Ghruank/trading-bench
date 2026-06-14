# reference-engine

**Language:** Rust  
**Role:** Canonical, audited FIFO price-time priority matching engine used as the correctness baseline for all participant submissions.

## Responsibilities

- Implement a strict price-time priority (FIFO) order book for multiple symbols simultaneously.
- Accept orders over a gRPC interface so `correctness-validator` can replay arbitrary order sequences.
- Support order types: limit, market, cancel.
- Produce deterministic fill output: given the same sequence of orders, always produce the exact same fills in the exact same order.
- Expose a stateless replay API so validation can run multiple concurrent replays without shared state.
- Optionally run as a live TCP server (same protocol as the sandboxed participant engines) so developers can test their bots against a known-correct engine.

## Order Book Rules

- **Price priority:** best bid (highest) and best ask (lowest) are matched first.
- **Time priority:** among orders at the same price, the oldest resting order is matched first (FIFO).
- **Self-trade prevention:** orders from the same participant ID do not match each other.
- **Market orders:** executed immediately at best available price; rejected if the book is empty.
- **Cancels:** acknowledged immediately; any pending fills already in flight are still valid.

## gRPC API

```protobuf
service ReferenceEngine {
  rpc Replay (stream Order) returns (stream Fill);
  rpc ResetBook (ResetRequest) returns (ResetResponse);
  rpc Healthz (HealthRequest) returns (HealthResponse);
}
```

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `GRPC_PORT` | `50051` | gRPC listen port |
| `TCP_PORT` | `7070` | Live order entry port (optional) |
| `MAX_SYMBOLS` | `1000` | Maximum tracked symbols |
| `MAX_BOOK_DEPTH` | `10000` | Max resting orders per side per symbol |

## Local Dev

```bash
cargo run --bin reference-engine
```

## Testing

The engine has an extensive property-based test suite (using `proptest`) that verifies price-time ordering invariants hold for randomly generated order sequences.

```bash
cargo test
cargo test --test invariants  # property-based suite
```
