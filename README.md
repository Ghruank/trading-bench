# trading-bench

A distributed platform for **benchmarking trading matching-engine submissions** under
realistic, adversarial load.

Contestants submit source code (**Go, Rust, or C++**). The platform compiles it, runs it
inside a **gVisor**-sandboxed container, drives it with a coordinated fleet of open-loop
load bots across three load profiles, validates every fill against a reference FIFO
matching engine, scores it on a composite of **latency + throughput + correctness**, and
streams a live leaderboard.

The hard part is that the platform is *itself* a low-latency distributed system whose job
is to measure the latency of another one — any GC pause, scheduling stall, or
coordinated-omission artifact in the measurement apparatus is indistinguishable from
latency in the system under test. Every choice here (GC-free bots, a GC-free broker,
mergeable HdrHistograms, a deterministic replay oracle, user-space-kernel isolation of
untrusted code) is in service of measuring fairly without becoming the bottleneck.

> **Built with:** Go · Rust (Tokio) · SvelteKit + D3 · Redpanda · TimescaleDB · Redis ·
> gVisor · Docker Compose · K3s

---

## Table of contents

- [How it works](#how-it-works)
- [Architecture](#architecture)
- [Repository layout](#repository-layout)
- [Services](#services)
- [Prerequisites](#prerequisites)
- [Quick start](#quick-start)
- [Submitting an engine](#submitting-an-engine)
- [Watching a run](#watching-a-run)
- [The contestant contract](#the-contestant-contract)
- [Scoring](#scoring)
- [Data stores & key schemas](#data-stores--key-schemas)
- [Development](#development)
- [Kubernetes (K3s) deployment](#kubernetes-k3s-deployment)
- [Tech stack — and why](#tech-stack--and-why)
- [Troubleshooting](#troubleshooting)
- [Docs](#docs)

---

## How it works

A submission flows through five planes. Each hand-off is an **event** (Redpanda) or a
**state change** (Redis) owned by exactly one service and observed by the next — there is
no synchronous RPC chain to cascade-fail.

1. **Submit** — `upload-api` accepts a multipart upload, validates it by **magic bytes**
   (not file extension), stores the archive, and publishes a `submission-events` record.
2. **Build & sandbox** — `sandbox-runner` consumes the event, builds the code in a
   throwaway language container, deploys the binary under the **gVisor `runsc`** runtime
   (2 CPU / 512 MB / isolated network), health-checks it, and marks it `running`.
3. **Load** — `bot-coordinator` sees the `running` submission and orchestrates three load
   profiles in sequence (**steady → stepup → spike**) by issuing `bot-commands`. The
   `bot-worker` fleet (4 replicas) drives concurrent HTTP orders and records
   coordinated-omission-corrected latency into HdrHistograms. Every order and fill is
   logged to Redis.
4. **Aggregate, validate & score** — `telemetry-ingester` merges the fleet's histograms
   into TimescaleDB. On `scoring-ready` it replays the captured order log through the
   **reference-engine** (the correctness oracle), diffs the fills to a
   `correctness_ratio`, then computes a composite score and writes it to a Redis sorted
   set.
5. **Serve** — `leaderboard-api` streams the ranking over WebSocket; the SvelteKit
   frontend renders it live.

---

## Architecture

```
   contestant
       |
       |  POST /api/v1/submit  (zip + language + contestant_id)
       v
   +--------------------------------------------------------+
   | upload-api  (Go)                                       |
   | magic-byte validation; publishes submission-events     |
   +--------------------------------------------------------+
       |
       |  submission-events
       v
   +--------------------------------------------------------+
   | sandbox-runner  (Go)                                   |
   | builds + runs the binary under gVisor (runsc)          |
   | 2 CPU / 512 MB, isolated network, then health-check    |
   +--------------------------------------------------------+
       |
       |  submission:{id} = RUNNING + host_port   (Redis)
       v
   +--------------------------------------------------------+
   | bot-coordinator  (Rust)                                |
   | drives 3 profiles in sequence:                         |
   | steady  ->  stepup  ->  spike                          |
   +--------------------------------------------------------+
       |
       |  bot-commands
       v
   +--------------------------------------------------------+
   | bot-worker x4  (Rust + Tokio)                          |
   | open-loop HTTP order load (limit/market/cancel)        |
   | HdrHistogram + coordinated-omission correction         |
   +--------------------------------------------------------+
       |
       |  POST /order   (fills come back in the response)
       v
   +--------------------------------------------------------+
   | CONTESTANT ENGINE   (gVisor sandbox)                   |
   | POST /order -> ack; returns fills in the response      |
   +--------------------------------------------------------+
       |
       |  orderlog:{id} / fills:{id}  (Redis)
       |  bot-telemetry  (Redpanda)
       v
   +--------------------------------------------------------+
   | telemetry-ingester  (Go)                               |
   | merge histograms  ->  p50/p90/p99  ->  TimescaleDB     |
   | correctness validator  ->  reference-engine (Rust)     |
   | score = 0.40*latency + 0.35*tps + 0.25*correctness     |
   | (+ multiplicative correctness gate)                    |
   +--------------------------------------------------------+
       |
       |  ZADD leaderboard . score:{id} . correctness:{id}  (Redis)
       v
   +--------------------------------------------------------+
   | leaderboard-api  (Go)                                  |
   | REST + WebSocket; live push on Redis keyspace change   |
   +--------------------------------------------------------+
       |
       v
   +--------------------------------------------------------+
   | frontend  (SvelteKit + D3)                             |
   | Bloomberg-terminal live dashboard                      |
   +--------------------------------------------------------+
```

> The diagram reflects the **built** system. `docs/ARCHITECTURE.md` is the full RFC and is
> intentionally more aspirational in places (it sketches a raw-TCP wire protocol and an
> Orchestrator/Envoy control plane). **Trust the code where they differ.**

---

## Repository layout

```
trading-bench/
├── services/
│   ├── upload-api/          # Go  — HTTP submission API (cmd/ + internal/)
│   ├── sandbox-runner/      # Go  — build + gVisor deploy; minimal Docker API client
│   │                        #       (internal/dockerapi/, pipeline/, consumer/, store/)
│   ├── reference-engine/    # Rust — FIFO price-time matching oracle (lib + stdin/stdout CLI)
│   ├── bot-coordinator/     # Rust — orchestrates the 3-profile benchmark sequence
│   ├── bot-worker/          # Rust — open-loop load fleet (worker.rs, profiles.rs, types.rs)
│   ├── telemetry-ingester/  # Go  — ingest + correctness validator + scoring engine
│   │                        #       (internal/ingest/, validator/, scorer/, hdrcodec/)
│   ├── leaderboard-api/     # Go  — REST + WebSocket leaderboard (internal/hub/, service/)
│   └── correctness-validator/  # README stub — the validator lives inside telemetry-ingester
│
├── frontend/
│   └── leaderboard/         # SvelteKit + TypeScript + D3, adapter-node
│       └── src/
│           ├── routes/      # /  (live leaderboard) and /submission/[id]  (drill-down)
│           ├── lib/         # ws.ts (WebSocket client), components/, stores/, format.ts
│           └── app.css      # Bloomberg-terminal design system (IBM Plex Mono)
│
├── infra/
│   ├── docker-compose.yml   # full local dev stack
│   ├── schemas/             # JSON wire contracts (bot-command.json, telemetry.json)
│   ├── timescaledb/init.sql # hypertable + table DDL
│   ├── test-fixtures/
│   │   └── sample-exchange/ # a sample Go engine + build.sh → sample-exchange.zip
│   ├── submissions/         # runtime scratch (archives, build output) — gitignored
│   └── k3s/                 # Kubernetes manifests (kustomize-based)
│       ├── deployments/  services/  hpa/  network-policies/
│       └── kustomization.yaml
│
├── docs/
│   ├── ARCHITECTURE.md      # full RFC: threat model, CO correction, scoring derivation
│   ├── submission.tex       # hackathon submission writeup (LaTeX source)
│   ├── submission.pdf       # compiled submission (compile.sh → pdflatex)
│   └── compile.sh           # builds submission.pdf
│
├── Makefile                 # dev-up, demo, run-benchmark, check-*, k3s-* …
├── CLAUDE.md                # repo guide / design-decision notes
└── README.md
```

Each Go service is an **independent module** (its own `go.mod`); each Rust service is its
own crate (its own `Cargo.toml`). There is no Go workspace — build/test per service (see
[Development](#development)).

---

## Services

| Service | Language | Role | Port |
|---|---|---|---|
| `upload-api` | Go | HTTP submission API; stores archive, magic-byte validation, publishes event, writes status | **8081** |
| `sandbox-runner` | Go | Builds each submission, runs it under gVisor (runsc), health-checks, auto-tears-down | internal |
| `reference-engine` | Rust | Canonical FIFO price-time-priority matching oracle (`BTreeMap` levels, `HashMap` O(1) cancel) | CLI (stdin/stdout) |
| `bot-coordinator` | Rust | Orchestrates the 3-profile benchmark (steady → stepup → spike) | internal |
| `bot-worker` | Rust + Tokio | Open-loop load fleet (×4); HdrHistogram + CO correction + order/fill capture | internal |
| `telemetry-ingester` | Go | Merges telemetry → TimescaleDB; runs the **correctness validator + scoring engine** | internal |
| `leaderboard-api` | Go | REST + WebSocket leaderboard, live via Redis keyspace notifications | **8090** |
| `frontend/leaderboard` | SvelteKit + D3 | Bloomberg-terminal-style live dashboard | **3000** |

**Infrastructure:** Redpanda `9092` (Kafka API) / `8080` (Console) · TimescaleDB `5432` ·
Redis `6379`.

---

## Prerequisites

- **Docker** + **Docker Compose v2** (`docker compose`, not `docker-compose`).
- **gVisor** (`runsc`) installed on the host and registered with the Docker daemon —
  required to actually sandbox contestant containers. Verify with:
  ```bash
  docker info --format '{{json .Runtimes}}'   # must include "runsc"
  ```
  Install: <https://gvisor.dev/docs/user_guide/install/>.
- **make**, `curl`, and (for the sample fixture) `zip`.
- For per-service development only: **Go 1.21+**, a **Rust** toolchain, **Node 18+**.

> The platform uses **Docker-out-of-Docker (DooD)**: `sandbox-runner` launches contestant
> containers via the host Docker socket, so bind-mount paths resolve against the **host**
> filesystem. `make dev-up` writes `infra/.env` with `HOST_SUBMISSIONS_DIR` for exactly
> this reason — prefer the Makefile over hand-rolled `docker compose` invocations.

---

## Quick start

```bash
# 1. Bring up the full stack (infra + all application services).
make dev-up

# 2. (first time only) build the sample engine zip.
cd infra/test-fixtures/sample-exchange && bash build.sh && cd -

# 3. Submit the sample engine.
curl -X POST http://localhost:8081/api/v1/submit \
  -F file=@infra/test-fixtures/sample-exchange.zip \
  -F language=go \
  -F contestant_id=demo

# 4. Watch it live.
make open-leaderboard            # opens http://localhost:3000
```

Or do it all in one shot:

```bash
make demo        # dev-up → submit the sample → open the leaderboard
```

Tear everything down (containers **and** volumes):

```bash
make dev-down
```

---

## Submitting an engine

`POST /api/v1/submit` (multipart/form-data):

| Field | Required | Notes |
|---|---|---|
| `file` | ✅ | A **flat ZIP** (`zip -j`) or gzip-tar archive of the source, or — for `binary` — a single pre-compiled executable named `submission` or `main`. Validated by magic bytes. |
| `language` | ✅ | One of `go`, `rust`, `cpp` (source code), or `binary` (pre-compiled executable — skips the build container). |
| `contestant_id` | ✅ | Free-form identifier shown on the leaderboard. |

```bash
curl -X POST http://localhost:8081/api/v1/submit \
  -F file=@my-engine.zip -F language=rust -F contestant_id=team-alpha
# → 202 { "submission_id": "…", "status": "queued" }
```

Poll status:

```bash
curl http://localhost:8081/api/v1/submit/<submission_id>/status
# queued → building → starting → running → completed   (or failed)
```

> **Archive format matters.** Archives must be **flat** — `go.mod` / `Cargo.toml` must sit
> at the archive root so they land directly at `/src/` in the build container. The sample
> fixture builds with `zip -j9`; `zip -r` (with a directory prefix) will fail the build.

---

## Watching a run

Once a submission is `running`, `bot-coordinator` picks it up within ~3s and runs the
three profiles. Handy Makefile targets while it runs:

```bash
make watch-telemetry           # tail the bot-telemetry Redpanda topic
make check-score SUBID=<id>    # show a submission's score breakdown
make check-leaderboard         # top-10 by composite score
make dev-logs                  # tail all service logs
make ps                        # list running containers
```

To re-drive a benchmark by hand without re-uploading (sets `submission:<id>` to `running`
so the coordinator re-triggers within 3s):

```bash
make run-benchmark SUBID=<id> [PORT=<engine-port>]
```

> The coordinator claims `run:<id>` with `SET … NX`, so a completed run blocks a re-run.
> Delete that key first to re-run the same submission ID:
> `docker exec redis redis-cli DEL run:<id>`.

---

## The contestant contract

Bots drive the engine over **HTTP**. The engine must expose:

- `POST /order` — accept a JSON order; any `2xx` is an ack. Optionally return matched
  fills in the response body so they can be validated.
- `GET /health` — return `200` when ready (sandbox-runner gates the run on this).
- It must listen on the port given in the `PORT` env var (the sample uses `8080`).

**Order** (request body):

```json
{
  "order_id": "uuid",
  "order_type": "limit | market | cancel",
  "side": "buy | sell",
  "price": 100.25,           // null for market / cancel
  "quantity": 10.0,
  "timestamp_ns": 1234567890
}
```

**Fill** (optional, in the `/order` response `fills` array — used for correctness scoring):

```json
{ "maker_order_id": "…", "taker_order_id": "…", "price": 100.25, "quantity": 5.0 }
```

A reference implementation lives in
[`infra/test-fixtures/sample-exchange/main.go`](infra/test-fixtures/sample-exchange/main.go).
Wire formats for the internal topics are pinned in
[`infra/schemas/`](infra/schemas) — treat those as the contract.

---

## Scoring

A composite of three independently-measured axes, with **correctness as a multiplicative
gate** rather than a tie-breaker:

```
score = 0.40 · latency_score      where latency_score = clamp(1 − worst_p99_ns / 1e9, 0, 1)
      + 0.35 · tps_score          where tps_score     = clamp(best_tps / 10000, 0, 1)
      + 0.25 · correctness_ratio

if correctness_ratio < 0.80:  score = score · correctness_ratio   # the gate
```

- **Latency** uses the **worst** p99 across all three profiles (the tail under stress).
- **TPS** uses the **best** sustained throughput across profiles.
- **Correctness** is `matched_fills / reference_fills − phantom_fills / reference_fills`,
  clamped to `[0, 1]`, from replaying the order log through the reference engine.
- The **gate** ensures a *fast-but-wrong* engine cannot buy back its score with speed: at
  low correctness the whole composite collapses toward zero.

The final score is written to a Redis **sorted set** (`ZADD leaderboard`) for O(log n)
ranked reads, plus a `score:{id}` hash and `run_metadata.composite_score` in TimescaleDB.
See `docs/ARCHITECTURE.md` §8 for the full derivation and the multiplicative-gate
rationale. Weights live in
[`services/telemetry-ingester/internal/scorer/scoring_engine.go`](services/telemetry-ingester/internal/scorer/scoring_engine.go).

---

## Data stores & key schemas

**Redpanda topics**

| Topic | Producer → Consumer | Payload |
|---|---|---|
| `submission-events` | upload-api / sandbox-runner / bot-coordinator | submission + status + `scoring-ready` events |
| `bot-commands` | bot-coordinator → bot-worker fleet | `start`/`stop` load commands (group `bot-workers`) |
| `bot-telemetry` | bot-worker → telemetry-ingester / coordinator | per-window HdrHistogram snapshots |

**Redis keys**

| Key | Owner | Contents |
|---|---|---|
| `submission:{id}` | upload-api / sandbox-runner | status, `host_port`, `container_id` |
| `run:{id}` | bot-coordinator | run state; claimed with `SET … NX` |
| `orderlog:{id}` / `fills:{id}` | bot-worker | every order sent / every contestant fill (for the validator) |
| `correctness:{id}` / `score:{id}` | telemetry-ingester | validator result / score breakdown |
| `leaderboard` (ZSET) | telemetry-ingester | `submission_id` ranked by composite score |

**TimescaleDB** (hypertables in `infra/timescaledb/init.sql`): `latency_samples`,
`tps_samples`, and `run_metadata` (merged percentiles, `correctness_ratio`,
`composite_score`).

---

## Development

Each service is its own module/crate, so target them individually:

```bash
# Go
go test ./services/upload-api/...
go test ./services/sandbox-runner/...
go test ./services/telemetry-ingester/...
go test ./services/leaderboard-api/...

# Rust
cargo test --manifest-path services/reference-engine/Cargo.toml
cargo test --manifest-path services/bot-coordinator/Cargo.toml
cargo test --manifest-path services/bot-worker/Cargo.toml

# Frontend
cd frontend/leaderboard && npm install && npm run dev      # dev server on :5173
```

Aggregate helpers (these dispatch to Go + Rust + frontend):

```bash
make test          # test-go + test-rust + test-frontend
make lint          # golangci-lint + cargo clippy -D warnings + npm lint
make fmt           # gofmt + cargo fmt + npm format
make build-services   # rebuild the upload-api + sandbox-runner images
```

> The aggregate `make test`/`lint`/`fmt` targets reference services that may not be wired
> into the aggregate yet and can fail partway through — prefer the per-service commands
> above during day-to-day work.

---

## Kubernetes (K3s) deployment

Production target. Manifests are kustomize-based under
[`infra/k3s/`](infra/k3s):

```bash
make k3s-apply               # kubectl apply -k infra/k3s/
make k3s-status              # kubectl get all -n trading-bench
make k3s-scale-bots N=8      # scale the bot-worker fleet
```

Highlights:

- **HPA** scales `bot-worker` 4→16 on CPU (`infra/k3s/hpa/bot-worker-hpa.yaml`).
- A **NetworkPolicy** (`network-policies/contestant-isolation.yaml`) enforces deny-all
  egress + bot-worker-only ingress for `role=contestant` pods — the cluster-level
  complement to gVisor.

See [`infra/k3s/README.md`](infra/k3s/README.md) for image build/load steps and the
divergences from the Compose stack (contestants still run via DooD).

---

## Tech stack — and why

| Technology | Why this over the alternative |
|---|---|
| **gVisor (runsc)** | A user-space kernel serves the contestant's syscalls, collapsing the host-kernel attack surface — a plain container shares the host kernel, where one syscall bug is a full escape. |
| **Rust + Tokio** (bots) | No GC stop-the-world pauses → deterministic tail latency, so the load generator never injects jitter into the measurement (rules out Python/GIL, beats Go's GC on the hot path). |
| **Redpanda** | Kafka API with no JVM and no ZooKeeper — removes GC pauses from the telemetry path and ships as a single binary (vs Apache Kafka). |
| **TimescaleDB** | Postgres hypertables + *full SQL* to join time-series against run metadata (vs Influx/Prometheus pure TSDBs). |
| **HdrHistogram** | Constant-time recording, bounded memory, and — critically — **mergeable** histograms, so per-bot percentiles combine correctly (you cannot average p99s). |
| **Redis (ZSET)** | O(log n) ranked leaderboard writes + keyspace/pub-sub fan-out for live updates (vs re-querying SQL every tick). |
| **SvelteKit + D3** | Compiled, fine-grained reactivity and a small bundle for high-frequency UI updates (vs React's vDOM diffing). |
| **K3s** | Single-binary Kubernetes with a `RuntimeClass` to wire in gVisor and an HPA for the bot fleet (vs full upstream K8s). |

---

## Troubleshooting

| Symptom | Likely cause / fix |
|---|---|
| `submit` succeeds but status stays `failed` with a build error | Archive isn't flat — rebuild with `zip -j`, not `zip -r`. |
| Status reaches `starting` then `failed: health check` | Engine didn't return `200` on `GET /health` within 30s, or isn't listening on `$PORT`. |
| `sandbox-runner` errors creating the contestant container | gVisor not installed/registered — check `docker info --format '{{json .Runtimes}}'` for `runsc`. |
| Bind-mount / "no such file" errors from the runner | DooD path mismatch — bring the stack up with `make dev-up` so `infra/.env` (`HOST_SUBMISSIONS_DIR`) is set. |
| Re-submitting the same ID does nothing | `run:<id>` is already claimed — `docker exec redis redis-cli DEL run:<id>`. |
| Leaderboard empty after a run | Confirm the run reached `scoring-ready` (`make dev-logs`); check `make check-score SUBID=<id>`. |

---

## Docs

- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — full RFC: threat model, coordinated-omission
  correction, correctness methodology, scoring derivation, failure-mode analysis.
- [docs/submission.pdf](docs/submission.pdf) — hackathon submission writeup (build with `bash docs/compile.sh`).
- [infra/k3s/README.md](infra/k3s/README.md) — Kubernetes deployment notes.
- [CLAUDE.md](CLAUDE.md) — repo guide and design-decision rationale.
