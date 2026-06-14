# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A distributed platform for benchmarking trading matching-engine implementations. Contestants submit source code (Go, Rust, C++); the platform compiles it, runs it in a gVisor-sandboxed container, drives it with a bot fleet, validates correctness against a reference FIFO engine, and streams a live leaderboard.

## Development commands

```bash
make dev-up          # start full local stack (infra + upload-api + sandbox-runner)
make dev-down        # tear down all containers + volumes
make build-services  # rebuild upload-api and sandbox-runner Docker images
make dev-logs        # tail all logs
make ps              # show running containers
make test-submit     # submit a test Rust archive and poll status
```

Test / lint / format the whole tree (dispatches to Go, Rust, and frontend):
```bash
make test            # test-go + test-rust + test-frontend
make lint            # golangci-lint + cargo clippy -D warnings + npm lint
make fmt             # gofmt + cargo fmt + npm format
```
These aggregate targets reference the not-yet-implemented services (`correctness-validator`, `leaderboard-api`, frontend), which have no module/package yet — so they currently fail partway through. Prefer the per-service commands below until those services exist.

Per-language / per-service (each Go service and each Rust crate is its own module, so target them individually):
```bash
go test ./services/upload-api/...
go test ./services/sandbox-runner/...
go test -run TestName ./services/upload-api/...          # single Go test

cargo test --manifest-path services/reference-engine/Cargo.toml
cargo test --manifest-path services/bot-coordinator/Cargo.toml
cargo test --manifest-path services/reference-engine/Cargo.toml book::tests::name   # single Rust test
```

Drive a benchmark by hand without re-uploading (sets `submission:<id>` to `running` so bot-coordinator picks it up within 3s), then watch the telemetry stream:
```bash
make run-benchmark SUBID=<submission-id> [PORT=<engine-port>]
make watch-telemetry   # tail the bot-telemetry Redpanda topic
```

End-to-end smoke test with the sample Go exchange:
```bash
# Build the zip first (only needed once or after editing sample-exchange)
cd infra/test-fixtures/sample-exchange && bash build.sh && cd ../../..

curl -X POST http://localhost:8081/api/v1/submit \
  -F "file=@infra/test-fixtures/sample-exchange.zip" \
  -F "language=go" \
  -F "contestant_id=test-contestant"

# Poll status (replace ID from above response)
curl http://localhost:8081/api/v1/submit/<id>/status

# Read full Redis status record (includes host_port, container_id)
docker exec redis redis-cli GET "submission:<id>"
```

Check sandbox-runner logs for pipeline details:
```bash
docker compose -f infra/docker-compose.yml logs -f sandbox-runner
```

K3s deployment (the production target; manifests in `infra/k3s/`, kustomize-based):
```bash
make k3s-apply              # kubectl apply -k infra/k3s/
make k3s-status             # kubectl get all -n trading-bench
make k3s-scale-bots N=8     # scale the bot-worker fleet
```
See `infra/k3s/README.md` for building/loading images (`trading-bench/<svc>:latest` into K3s containerd) and the divergences from the compose stack (contestant workloads still use DooD, so the `contestant-isolation` NetworkPolicy only binds once contestants run as `role=contestant` pods; telemetry-ingester's image must bundle the reference-engine binary).

## Implementation status

**Implemented:**
- `upload-api` (Go) — HTTP API for code submissions; saves archive to disk, publishes to Redpanda, writes initial Redis status
- `sandbox-runner` (Go) — Redpanda consumer; extracts archive, builds in language container, launches gVisor runner container, health-checks it, tears down after timeout
- `reference-engine` (Rust) — canonical FIFO price-time-priority order book (library + stdin/stdout CLI driver)
- `bot-coordinator` (Rust) — polls Redis for `running` submissions and orchestrates the three-profile benchmark sequence over Redpanda
- `bot-worker` (Rust + Tokio) — consumes load commands, spawns N open-loop HTTP bots, records latency into an HdrHistogram, ships telemetry snapshots; also captures the order log (`orderlog:{id}`) and contestant fills (`fills:{id}`) to Redis for the correctness validator
- `telemetry-ingester` (Go) — consumes `bot-telemetry` into TimescaleDB (`tps_samples`, `latency_samples`, merged summary in `run_metadata`); on `scoring-ready` runs the **correctness validator** (`internal/validator`, replays the Redis order log through the reference-engine binary and diffs fills → `correctness:{id}` + `run_metadata.correctness_ratio`), then the **scoring engine** (`internal/scorer`, composite of worst-p99/best-tps/correctness → `ZADD leaderboard`, `score:{id}` hash, `run_metadata.composite_score`)

- `leaderboard-api` (Go) — REST + WebSocket leaderboard for the frontend. `GET /api/v1/leaderboard` (top-50 from `ZREVRANGE leaderboard` + `score:{id}` + `submission:{id}`), `GET /ws/leaderboard` (snapshot on connect, then live frames: leaderboard re-push on Redis keyspace change to the `leaderboard` ZSET + `status_update` from `submission-events`), `GET /api/v1/submission/{id}` drill-down (Redis + `run_metadata`/`tps_samples`), `GET /health`. Maintains a `submission_id→contestant_id` cache off `submission-events` (contestant_id isn't in `submission:{id}`).

- `frontend/leaderboard` (SvelteKit + TS + D3, `adapter-node`) — Bloomberg-terminal-styled dashboard. `/` (live leaderboard table + canvas sparkline + event feed + platform stats) and `/submission/[id]` (drill-down: score bars, profile table, D3 latency histogram, correctness grid). Seeds over REST, lives over the `leaderboard-api` WebSocket (`src/lib/ws.ts`, typed frames + backoff reconnect). Design system in `src/app.css`. Dev on :5173 (matches backend `CORS_ORIGIN`).

**Stubs only (README placeholder):**
- `correctness-validator` (the standalone service stub; the validator now lives inside telemetry-ingester)

## Architecture and critical design decisions

### Monorepo module layout
Each Go service is an **independent module** under `services/<name>/go.mod`. There is no `go.work` workspace. Build and test commands must be run per-module or with paths like `./services/upload-api/...`.

### Redpanda topics
Three topics carry the pipeline. JSON wire formats for the two bot topics are pinned in `infra/schemas/*.json` — **treat those as the contract and keep producer/consumer structs in sync with them.**

- `submission-events` — shared by upload-api and sandbox-runner. upload-api publishes submission events (contain `archive_path`); sandbox-runner publishes status-update events (no `archive_path`). sandbox-runner's consumer skips events where `archive_path == ""` to avoid re-processing its own updates — the `Event.IsSubmission()` check in `services/sandbox-runner/internal/broker/broker.go`. bot-coordinator also publishes a `scoring-ready` event here when a run completes.
- `bot-commands` — bot-coordinator → bot-worker fleet (`BotCommand`, schema `bot-command.json`). Consumer group `bot-workers`, so each command lands on exactly one worker replica. `start` launches the embedded load profile against `target_url`; `stop` drains the active run.
- `bot-telemetry` — bot-worker → telemetry-ingester / bot-coordinator (`TelemetrySnapshot`, schema `telemetry.json`). One message per bot per 5s window (`incremental`) plus a `final` per profile. The histogram is the bot's full cumulative HdrHistogram (base64 V2-serialized); `sample_count` / `tps_achieved` / error / timeout counts are per-window deltas.

### Redis key schemas
Two key namespaces, written by different services:

`submission:<id>` — submission status. Structs are **not identical** across writers:
- `upload-api/internal/store/redis.go` — `Status{SubmissionID, Status, Message}` — 3 fields
- `sandbox-runner/internal/store/redis.go` — `Status{SubmissionID, Status, Message, HostPort, ContainerID}` — 5 fields

sandbox-runner overwrites the key with the richer struct during the pipeline. upload-api's `/status` endpoint returns whatever is in Redis, but its Go struct only deserialises the 3 base fields — so `host_port` and `container_id` are present in Redis but **not returned by the HTTP endpoint** unless the upload-api Status struct is extended to match. bot-coordinator reads this key and requires `status == "running"` and a non-zero `host_port` to trigger a run.

`run:<id>` — owned by bot-coordinator; holds `RunState` (current profile, profiles completed, status). The run is claimed atomically with `SET run:<id> ... NX`, so a completed or in-flight run blocks re-triggering. `make run-benchmark` does not clear this key — delete it if you need to re-run the same submission ID.

`orderlog:<id>` and `fills:<id>` — Redis lists the bot fleet `RPUSH`es during a run: every order sent (in send sequence, `{order_id, type, side, price, quantity, sent_at_ns}`) and every fill the contestant returned (`{maker_order_id, taker_order_id, price, quantity}`). The correctness validator (`telemetry-ingester/internal/validator`) consumes both. Field names here differ from bot-worker's wire `Order` (`type`/`sent_at_ns` vs `order_type`/`timestamp_ns`) — keep the order-log entry serialization in sync with the validator's `loggedOrder` struct.

### Bot fleet flow
bot-coordinator runs a 3s poll loop (`poll_once`), scans `submission:*`, and for each `running` submission claims `run:<id>` via `SET NX`, then runs three profiles **in sequence**: `steady` → `stepup` → `spike` (definitions in `coordinator.rs::profiles`). For each profile it subscribes to `bot-telemetry` *before* publishing the `start` command (so the `final` snapshot can't be missed), waits for a `final` snapshot matching both submission and profile (or `duration + 30s`), then publishes `stop`. bot-worker holds a single active run at a time: a new `start` cancels the previous one via a `watch` channel.

### Contestant wire protocol (HTTP, not the RFC's TCP)
Bots drive the engine over **HTTP**: `POST {target_url}/order` with a JSON `Order` (`order_id`, `order_type` ∈ limit|market|cancel, `side`, `price` (nullable), `quantity`, `timestamp_ns`); a 2xx is an ack. The sample exchange (`infra/test-fixtures/sample-exchange/main.go`) also exposes `GET /health` and `GET /metrics`. Note this diverges from `docs/ARCHITECTURE.md`, which describes raw TCP binary frames, an Orchestrator/K3s/Envoy control plane, and a Scorer — that document is an **aspirational RFC**; the built system uses HTTP, docker-compose, and the Redis-polling bot-coordinator described above. Trust the code over the RFC for what exists today.

### Docker-out-of-Docker (DooD) and the custom Docker client
sandbox-runner spawns build and runner containers via the Docker socket mounted at `/var/run/docker.sock`. **The Docker daemon resolves bind-mount source paths against the HOST filesystem**, not the container filesystem.

This means all bind mounts must use the HOST-side absolute path of the submissions directory. `make dev-up` generates `infra/.env` with `HOST_SUBMISSIONS_DIR=/abs/path/to/infra/submissions`. The env var is injected into the sandbox-runner container and stored as `Config.HostSubmissionsDir`.

The Docker SDK (`github.com/docker/docker`) is **not used** because Go 1.21+ enforces per-module language versioning and the SDK's old `go.mod` (`go 1.10`) makes `errors.Is`/`errors.As` unavailable inside the SDK. Instead, `services/sandbox-runner/internal/dockerapi/` is a minimal Docker Engine REST API client speaking HTTP directly over the Unix socket (`apiVersion = "v1.41"`).

### gVisor (runsc) requirement
Runner containers use `Runtime: "runsc"`. gVisor must be installed on the host (`/usr/bin/runsc`). `docker info --format '{{json .Runtimes}}'` should show `runsc`. Build containers use the default OCI runtime.

### contestant-net network
docker-compose declares `contestant-net` with `name: contestant-net` (preventing the `infra_contestant-net` project-prefix name). sandbox-runner calls `EnsureNetwork` which looks up exactly `"contestant-net"`. The network has `internal: true` — no external routing.

### Health checking across container boundaries
When sandbox-runner is containerised, contestant containers bind ports on `0.0.0.0` (host network). sandbox-runner reaches them via `host.docker.internal` (resolved via `extra_hosts: host-gateway` in docker-compose). Config field `HealthCheckHost` defaults to `"localhost"` for standalone runs; docker-compose sets it to `"host.docker.internal"`.

### Archive format for submissions
Archives must be **flat ZIPs** (no directory prefix) so that after extraction, `go.mod` / `Cargo.toml` land directly at `/src/` inside the build container. The reference test zip is built with `zip -j9` in `infra/test-fixtures/sample-exchange/build.sh`. `zip -r` (with directory prefix) will fail because the Go build container uses `-o /output/solution .` and won't find a `main` package.

Go build command inside the build container is `go build -o /output/solution .` (not `./...`). `./...` has module resolution edge cases inside ephemeral build containers.

### Runtime base images
- `upload-api` — `alpine:3.19` (needs `/bin/sh` and `wget` for the docker-compose healthcheck)
- `sandbox-runner` — `gcr.io/distroless/static-debian12` (root, not `:nonroot`, so it can read the Docker socket owned by root:docker)

Using `:nonroot` for either image breaks things: upload-api can't write to the root-owned submissions volume; sandbox-runner can't connect to the Docker socket.

### Contestant container spec
Name: `contestant-<submissionID>`. Runtime: `runsc`. Resources: 2 CPUs, 512 MB RAM. Port: random in `[10000, 20000]` bound on `0.0.0.0`. Binary mounted read-only at `/solution`. Attached to `contestant-net`.
