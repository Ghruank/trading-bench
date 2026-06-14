# correctness-validator

**Language:** Go  
**Role:** Validates that a participant's matching engine produces fills that are consistent with price-time priority (FIFO) rules by replaying order flow through the reference engine and diffing outputs.

## Responsibilities

- Consume fill events from `bench.fills` (produced by `telemetry-ingester`).
- Reconstruct the full order sequence for each `run_id` from TimescaleDB.
- Replay that same sequence through `reference-engine` via its gRPC API.
- Compare participant fills against reference fills:
  - Every fill must match a valid reference fill (no phantom fills).
  - No reference fill may be missed (no skipped fills).
  - Fill prices and quantities must match exactly.
  - Execution order must respect price-time priority within each symbol.
- Emit a validation result (pass/fail + per-violation details) to Redpanda (`bench.validation`) and write a summary record to PostgreSQL.
- Expose `/validate/{run_id}` HTTP endpoint for on-demand re-validation.

## Violation Types

| Code | Description |
|---|---|
| `PHANTOM_FILL` | Fill returned by participant engine with no matching reference fill |
| `MISSED_FILL` | Reference engine produced a fill that participant missed |
| `WRONG_PRICE` | Fill executed at incorrect price |
| `PRIORITY_VIOLATION` | Order executed out of price-time priority sequence |
| `QTY_MISMATCH` | Fill quantity does not match reference |

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `localhost:9092` | Broker list |
| `DB_URL` | — | TimescaleDB / PostgreSQL connection |
| `REFERENCE_ENGINE_ADDR` | `reference-engine:50051` | gRPC address of reference engine |
| `CONSUMER_GROUP` | `correctness-validator` | Redpanda consumer group |
| `PORT` | `8082` | HTTP listen port |

## Local Dev

```bash
go run ./cmd/validator
```
