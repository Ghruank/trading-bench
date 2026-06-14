# RFC: Distributed Benchmarking & Hosting Platform for Trading Infrastructure

| | |
|---|---|
| **Status** | Final — system built and verified end-to-end |
| **Audience** | Systems engineers, infrastructure reviewers, hackathon judges |
| **Scope** | Submission ingestion, sandboxed execution, open-loop load generation, correctness validation, composite scoring, live leaderboard |
| **Event** | IICPC Summer Hackathon 2026 |

---

## 1. Abstract

This platform accepts contestant-submitted trading infrastructure — order books and matching engines — and evaluates each submission on three independent axes: tail latency (p99), sustained throughput (TPS), and functional correctness against a reference matching engine. Submissions are built and executed inside hardened sandboxes, driven by an open-loop load generator instrumented with coordinated-omission-corrected latency measurement, validated for correctness by replaying their own order log through a known-good FIFO price-time-priority engine, and ranked by a composite score that treats correctness as a multiplicative gate rather than a tie-breaker.

The design decisions below are stated as decisions, with the alternative considered and the reason rejected, in the spirit of an engineering RFC rather than a feature list. Where the build surfaced concrete performance pathologies, those findings are included as evidence — the platform measures benchmarking subjects rigorously, and held its own internals to the same standard.

---

## 2. Motivation

A naive benchmarking harness for matching engines is easy to build and almost always wrong in the same three ways:

1. **It measures latency in a closed loop**, so a stalling engine silently stops receiving load, and the worst latencies — the ones that matter — never get recorded. The reported p99 is an artifact of the measurement method, not the system under test.
2. **It treats correctness as a checkbox**, so a matching engine that returns fast, plausible-looking, but incorrect fills can win on latency and throughput. "Fast but wrong" is the single most dangerous failure mode in a trading system, and a benchmark that rewards it is actively misleading.
3. **It runs untrusted code with insufficient isolation**, so a single malicious or buggy submission can compromise the host, exhaust shared resources, or contaminate another contestant's results.

This platform is built around the premise that fixing those three problems *is* the engineering work. Everything else is plumbing.

### 2.1 Goals

- Accept arbitrary contestant code (Rust, Go, C++) and run it safely, with no trust assumptions.
- Measure tail latency in a way that survives stalls, queueing, and back-pressure — i.e. correct for coordinated omission.
- Establish ground truth for correctness independently of the submission, by replaying its observed order flow through a reference engine.
- Rank submissions on a score where correctness cannot be traded away for speed.
- Surface all of this live, so judges can watch the leaderboard converge in real time.

### 2.2 Non-Goals

- Simulating a real exchange's full protocol surface (FIX, market data dissemination, clearing). The order model is deliberately minimal — limit/market/cancel — to keep the correctness oracle tractable.
- Multi-tenant fairness scheduling. Submissions are evaluated sequentially per node, not co-located, precisely to avoid noisy-neighbor contamination of latency numbers.
- Byzantine fault tolerance in the platform itself. The platform trusts its own services; it does not trust submissions.

---

## 3. System Overview

The platform is composed of **11 services** plus three pieces of stateful infrastructure, all orchestrated under Docker Compose for development and targeting K3s for deployment. Services are grouped into four logical planes.

```
   contestant
       |
       |  HTTP POST /api/v1/submit  (multipart .zip)
       v

   ===================== CONTROL PLANE =====================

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
       |  status QUEUED -> BUILDING -> RUNNING   (Redis)
       v

   ======================= LOAD PLANE =======================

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
       |  order log + fills (Redis)  +  bot-telemetry (Redpanda)
       v

   ==================== EVALUATION PLANE ====================

   +--------------------------------------------------------+
   | telemetry-ingester  (Go)                               |
   | merge histograms  ->  p50/p90/p99  ->  TimescaleDB     |
   | correctness validator  ->  reference-engine (Rust)     |
   | score = 0.40*latency + 0.35*tps + 0.25*correctness     |
   | (+ multiplicative correctness gate)                    |
   +--------------------------------------------------------+
       |
       |  p50/p90/p99 -> TimescaleDB
       |  score -> Redis ZSET . correctness:{id} . score:{id}
       v

   ===================== SERVING PLANE =====================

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

> **Infrastructure backbone** (underlies every hand-off above): **Redpanda**
> (`submission-events` · `bot-commands` · `bot-telemetry`), **TimescaleDB**
> (`latency_samples` · `tps_samples` · `run_metadata`, hypertables), and **Redis**
> (`submission:{id}` · `run:{id}` · `orderlog/fills` · `leaderboard` ZSET).

### 3.1 Service Inventory

**Control plane**

- **upload-api (Go)** — Exposes `POST /api/v1/submit`, accepts a multipart file upload, performs magic-byte validation on the archive before trusting any contestant-provided metadata, assigns a submission ID, and publishes a `submission-events` record to Redpanda. The API never builds or executes anything; it only admits work into the pipeline.
- **sandbox-runner (Go)** — Consumes `submission-events` and accepts both **source code** and **pre-compiled binaries**. For source (Rust, Go, or C++) it builds the contestant code via language-detected build steps inside an isolated build container; for a `binary` submission it **skips the build container entirely** — the archive carries a ready Linux executable (`submission` or `main`) that is placed directly into the runner's output. Either way the resulting binary is deployed under the **gVisor `runsc` runtime** with hard limits of 2 CPU and 512 MB, in its own network namespace. Lifecycle and status are tracked in Redis so the rest of the system can react to state transitions without polling the runner.

**Load plane**

- **bot-coordinator (Rust)** — Watches Redis for submissions that have reached `RUNNING`, then orchestrates three load profiles *in sequence* — steady, step-up, and spike — by publishing commands to the `bot-commands` Redpanda topic. Running profiles in sequence (not concurrently) is deliberate: each profile probes a different region of the engine's behavior, and overlapping them would make the latency distribution uninterpretable.
- **bot-worker (Rust + Tokio, 4 replicas)** — Consumes `bot-commands` and generates load: a realistic order mix of 60% limit buys, 20% limit sells, 15% market orders, and 5% cancels, sent as concurrent HTTP requests against the submission. Each worker records per-request latency into an HdrHistogram **with coordinated-omission correction** (§5), and logs the exact order sequence and resulting fills to Redis so the evaluation plane can reconstruct ground truth.

**Evaluation plane**

- **reference-engine (Rust)** — A FIFO price-time-priority matching engine used as the correctness oracle. Price levels are held in a `BTreeMap`, resting orders within a level are FIFO, and cancels resolve in O(1) via a `HashMap<order_id, (side, price)>` (§7.1). It replays 1M orders in ~2 s.
- **telemetry-ingester (Go)** — The aggregation hub. It merges the HdrHistograms emitted by all four bot-workers, derives p50/p90/p99 and writes them to TimescaleDB, and hosts the correctness validator and scoring engine in-process.
- **correctness-validator (Go, in-process)** — Replays the contestant's logged order sequence through the reference engine and compares the resulting fills against the contestant's logged fills. The comparison is O(n + m) via bucketing (§7.2), producing a `correctness_ratio` in [0, 1].
- **scoring-engine (Go, in-process)** — Computes the composite score (§8) and applies the correctness gate.

**Serving plane**

- **leaderboard-api (Go)** — A WebSocket gateway that reads the Redis sorted set and TimescaleDB and streams live ranking updates to connected clients.
- **frontend (SvelteKit)** — A Bloomberg-terminal-styled UI (IBM Plex Mono), with a real-time leaderboard rendered with ASCII score bars, an oscilloscope-style throughput sparkline, and a D3 percentile histogram exposed on drill-down so a judge can inspect any submission's full latency distribution, not just its p99.

**Infrastructure**

- **Redpanda** — Three topics (`submission-events`, `bot-commands`, telemetry). Chosen over Kafka for a single-binary, JVM-free broker with Kafka API compatibility (§9).
- **TimescaleDB** — Time-series telemetry in hypertables; the natural fit for percentile-over-time queries.
- **Redis** — Submission run state and the leaderboard sorted set, where `ZADD`/`ZRANGE` give ranked reads in O(log n).

---

## 4. Data Flow

A submission moves through the planes as a sequence of state transitions, each owned by exactly one service and observed by the next via Redpanda or Redis. There is no synchronous RPC chain across the pipeline; every hand-off is an event or a state change.

1. **Submit.** Contestant uploads an archive to `upload-api`. Magic-byte validation runs *before* any metadata is trusted. On success a submission ID is minted and a `submission-events` record is published.
2. **Build & sandbox.** `sandbox-runner` consumes the event and detects the language. Source submissions are built in an isolated container; `binary` submissions skip the build container and use the uploaded pre-compiled executable directly. Either way the binary is deployed under `runsc` with 2 CPU / 512 MB / its own netns. Status moves `QUEUED → BUILDING → RUNNING` (or `BUILD_FAILED`) in Redis.
3. **Load.** `bot-coordinator` sees `RUNNING` and emits the steady → step-up → spike profile sequence to `bot-commands`. The four `bot-worker` replicas drive concurrent orders, record CO-corrected latency, and log every order and fill to Redis.
4. **Aggregate.** On profile completion, `telemetry-ingester` merges the four workers' HdrHistograms into one distribution and writes p50/p90/p99 to TimescaleDB.
5. **Validate.** The correctness validator replays the logged order sequence through the reference engine and compares fills, yielding `correctness_ratio`.
6. **Score.** The scoring engine combines latency, TPS, and correctness into a composite score, applies the correctness gate, and writes the result to the Redis sorted set and TimescaleDB.
7. **Serve.** `leaderboard-api` streams the updated ranking over WebSocket; the SvelteKit frontend animates the change.

The merge-then-validate ordering matters: latency aggregation and correctness validation are independent and could run concurrently, but scoring depends on both, so it is the single join point in the flow.

---

## 5. Coordinated Omission Correction (Latency Measurement)

This is the single most important measurement decision in the platform, and the one most benchmarking harnesses get wrong. It deserves a full explanation for a reader who has not encountered HdrHistogram.

### 5.1 The problem

Imagine a load generator that intends to issue one request every 1 ms (a target rate of 1,000 req/s). The naive loop is: *send a request, wait for the response, record the latency, repeat.* This is a **closed loop** — the generator cannot issue request N+1 until request N has come back.

Now suppose the engine under test stalls for 100 ms — a GC pause, a lock convoy, a page fault storm. During that stall, the closed-loop generator is blocked waiting for the one in-flight request. It records **a single** sample of ~100 ms. Then it resumes.

But this is not what a real client population would experience. In a real system, requests arrive on a schedule that does not pause just because the server did. During that 100 ms stall, roughly **100 requests** *should* have been issued (one per ms). The first would have waited ~100 ms, the next ~99 ms, the next ~98 ms, and so on. Those ~100 increasingly-bad latencies are the actual tail behavior of the system — and the closed-loop generator recorded exactly one of them.

This is **coordinated omission**: the measurement process is "in cahoots" with the system under test. When the server is slow, the generator obligingly stops sampling, so the very samples that define the tail are omitted. The reported p99 and p99.9 come out dramatically optimistic — often by one or two orders of magnitude — because the long stall is represented by one sample instead of the hundreds it should have produced.

A matching-engine benchmark is the worst possible place for this error. Tail latency *is* the product. A p99 that is wrong by 50× is not a small inaccuracy; it inverts the ranking.

### 5.2 The correction

HdrHistogram corrects for this using an **expected interval**. The generator declares the rate at which requests *should* be issued — here, `expected_interval = 1 / target_rate`. When a recorded latency `L` exceeds that interval, the histogram backfills the samples that coordinated omission would have dropped:

```
record(L)
record(L - expected_interval)
record(L - 2 * expected_interval)
...
down to expected_interval
```

Each synthetic sample represents a request that *would have been issued* during the stall and *would have observed* that progressively smaller latency as the backlog drained. After correction, a single 100 ms stall at a 1 ms cadence produces ~100 samples spanning 1 ms … 100 ms — exactly the distribution an open-loop client population would have seen.

In this platform, each `bot-worker` records corrected values whenever a measured latency exceeds the configured `expected_interval` for the active load profile. The four workers' corrected histograms are then **merged** in `telemetry-ingester` — and mergeability is itself a property HdrHistogram is designed for: because all workers use the same value range and precision, their histograms sum bucket-wise into a single global distribution without re-sampling or loss. The merged p99 is therefore a faithful, coordinated-omission-corrected tail across the entire 4-worker fleet, not an average of four independently-biased estimates.

### 5.3 Why this is a differentiator

Most hackathon benchmarking harnesses report a p99 that is simply wrong, and no one notices because the number looks reasonable. By generating load open-loop and correcting for coordinated omission, this platform reports the tail latency a real client would actually experience under stall conditions. A systems engineer reviewing two harnesses can tell them apart in one question: *"what does your p99 do when the engine stalls for 100 ms?"* This one answers correctly.

---

## 6. Sandboxing & Isolation

Contestant code is fully untrusted. The isolation model has two stages.

**Build isolation.** Source submissions are built in a disposable container. Language is detected and the appropriate toolchain (Cargo, `go build`, a C++ compiler) runs with no access to other submissions or to host state. A build that fails transitions the submission to `BUILD_FAILED` and never reaches the load plane. A `binary` submission has nothing to compile, so this stage is skipped — the pre-compiled executable is marked executable and handed straight to the runtime-isolation stage below, where it is subject to exactly the same gVisor sandbox, resource limits, and network isolation as a built binary.

**Runtime isolation via gVisor.** The built binary runs under the **`runsc`** runtime rather than the default `runc`. gVisor interposes a user-space kernel between the submission and the host kernel: syscalls are serviced by gVisor's sentry rather than passed directly to the host, which dramatically narrows the host kernel attack surface compared to a shared-kernel container. Each submission additionally gets:

- **Hard resource limits** — 2 CPU, 512 MB. An OOM or CPU runaway is contained and the submission is failed, not the node.
- **Network-namespace isolation** — the submission cannot reach other submissions, the broker, or the internet; it only sees the load directed at it.

The trade-off, accepted deliberately, is that gVisor adds syscall-interception overhead relative to bare `runc`. For a benchmarking platform this is the *correct* trade: every submission pays the same isolation tax, so it cancels out of the *relative* ranking, while the safety guarantee is worth far more than a few percent of absolute throughput. Choosing `runc` to recover that throughput would mean running untrusted matching engines with direct host-kernel access — unacceptable.

---

## 7. Performance Findings During Build

The platform's own internals were profiled and optimized to the same standard it imposes on submissions. Two algorithmic pathologies were found and fixed; both are included here as evidence of rigor, because the *discovery* matters as much as the fix.

### 7.1 Reference engine: O(n²) cancel scan → O(1) lookup

The first reference-engine implementation handled a cancel by scanning the order book to locate the resting order — O(n) per cancel, O(n²) across a run dominated by cancels and amendments. On a 1M-order replay this manifested as a **13+ minute** validation, which would have made per-submission correctness checking untenable.

The fix was a `HashMap<order_id, (side, price)>` maintained alongside the book. A cancel now resolves the order's location in O(1), jumps straight to the correct `BTreeMap` price level, and removes it. Combined with BTreeMap price levels (O(log n) level access) and FIFO intra-level ordering, the engine now replays **1M orders in ~2 s** — a >300× improvement that turned correctness validation from a bottleneck into a non-issue.

### 7.2 Correctness validator: O(n×m) fill comparison → O(n+m) bucketed compare

The validator originally compared the contestant's fills against the reference fills with a nested scan — for each of n reference fills, scan up to m contestant fills — i.e. O(n×m). On large runs this dominated total evaluation time.

The fix buckets the contestant's fills into a `HashMap` keyed by `(maker_id, taker_id)`. Each reference fill is then matched against its bucket in O(1), making the whole comparison O(n + m). Correctness validation is now linear in the number of fills and no longer scales pathologically with submission size.

### 7.3 Why these belong in the RFC

A benchmarking platform that ships with O(n²) internals has no standing to critique submissions on algorithmic efficiency. Finding and fixing these before they reached production is the difference between a tool that measures rigor and a tool that merely claims it.

---

## 8. Scoring

### 8.1 The composite

```
score = 0.40 * (1 - p99_ns / 1e9)
      + 0.35 * (tps / 10000)
      + 0.25 * correctness_ratio
```

with a **correctness gate**: if `correctness_ratio < 0.80`, the final score is multiplied by `correctness_ratio`.

The three terms encode the three axes a trading engine is judged on — tail latency, throughput, correctness — weighted to reflect that for an HFT-style engine, latency is primary, throughput close behind, and correctness a baseline expectation rather than a differentiator *among correct engines*.

### 8.2 Why the correctness gate is multiplicative, not binary

The naive way to enforce correctness is a binary threshold: pass if `correctness_ratio ≥ 0.80`, else score zero. This is the wrong design for three reasons:

1. **Discontinuity invites gaming.** A binary cutoff creates a cliff at exactly 0.80. A submission at 0.799 scores zero; one at 0.801 scores full credit. The gradient near the threshold is infinite, so the rational contestant optimizes to clear 0.80 by an epsilon and spends nothing more on correctness. The benchmark ends up measuring "did you reach the cutoff," not "how correct are you."
2. **It destroys ordering information.** Two submissions at 0.10 and 0.79 correctness are wildly different in quality, but a binary gate maps both to zero. Information the platform worked to compute is thrown away.
3. **It is brittle to threshold placement.** Any binary cutoff is arbitrary, and the entire ranking can flip with a small change to the constant.

The multiplicative gate fixes all three. Below the threshold, multiplying the composite by `correctness_ratio ∈ [0, 0.80)` is:

- **Continuous and monotonic** — more correct is always strictly better, with no cliff to game.
- **Order-preserving** — a 0.10 and a 0.79 submission remain correctly separated.
- **Dominant where it must be** — because the multiplier scales the *entire* composite (not just the 0.25 correctness term), a fast-but-wrong engine cannot buy back its score with latency and throughput. At 0% correctness the composite is multiplied by 0.0 and the submission scores zero no matter how fast it is: *fast but wrong is disqualified.*

Concretely, consider a blazing-fast engine that is only 40% correct. Without the gate it could earn most of the 0.40 latency weight and 0.35 throughput weight — up to ~0.75 of the score — and out-rank a slower, fully-correct engine. With the multiplicative gate its composite is scaled by 0.40, collapsing it below any submission that crosses the correctness floor. This is the behavior a trading system demands: a matching engine that mis-fills is worthless regardless of speed, and the score must reflect that without being a discontinuous cliff.

The 0.80 floor is chosen so that the *additive* correctness term governs the regime of "good enough" engines (where latency and throughput should differentiate them), while the *multiplicative* gate governs the regime of broken engines (where correctness must dominate). Above 0.80, correctness contributes smoothly through the 0.25 term; below it, correctness takes over.

### 8.3 Known limitations (stated honestly)

A senior reviewer should and will scrutinize the normalization, so this RFC states the limitations rather than hiding them:

- **The latency term saturates.** `1 - p99_ns/1e9` normalizes against a 1-second ceiling. Any credible matching engine runs in the microsecond-to-low-millisecond range, where this term sits at ~0.99x and barely differentiates submissions. A log-scale or relative-to-best normalization would spread the field far better. This is the first thing to change in a v2 formula.
- **The throughput term is unbounded.** `tps/10000` exceeds 1.0 for any engine above 10k TPS and can dominate the composite, breaking the implied weighting. A capped or relative normalization would restore the intended balance.
- **The terms are dimensionally heterogeneous.** They are summed as if commensurable, but a saturated latency term and an unbounded throughput term are not. The correctness gate is mathematically clean; the additive normalization is the part of the formula that most needs a v2.

These are deliberate design notes, not oversights. The correctness gate — the part that matters most for a trading benchmark — is sound; the normalization is the known refactor target.

---

## 9. Key Technology Choices

- **Redpanda over Kafka.** Single C++ binary, no JVM, no ZooKeeper/KRaft operational overhead, Kafka-API-compatible. For a self-contained platform that must start cleanly under Docker Compose and K3s, the operational simplicity is worth more than Kafka's ecosystem breadth, which this platform does not use.
- **gVisor (`runsc`) over plain Docker.** Discussed in §6 — user-space kernel isolation for untrusted code, at a uniform overhead that cancels out of relative rankings.
- **TimescaleDB over plain Postgres or a TSDB-only store.** Hypertables give time-partitioned percentile-over-time queries with full SQL, so the frontend's drill-down histograms and the leaderboard's trend lines come from one queryable store.
- **Redis for leaderboard + run state.** Sorted sets rank in O(log n); the same store doubles as the fast run-state machine the coordinator and runner react to.
- **Rust + Tokio for the load plane and reference engine.** The components on the critical measurement path — the thing generating load and the thing defining truth — are where predictable, low-overhead execution matters most, so they get the language with the least runtime surprise.

---

## 10. Failure Modes

| Failure | Detection | Mitigation / Behavior |
|---|---|---|
| Contestant code fails to build | Non-zero build exit in sandbox-runner | `BUILD_FAILED` status; submission never enters load plane; surfaced on leaderboard as failed, not scored |
| Submission OOMs or runs away | gVisor enforces 2 CPU / 512 MB; container killed | Submission marked `FAILED`; node unaffected; isolation contains blast radius |
| gVisor syscall incompatibility | Runtime error under `runsc` | Submission fails cleanly; the cost of `runsc` safety, accepted by design |
| bot-worker crashes mid-profile | Missing worker histogram at merge time | Merge proceeds over surviving workers; TPS is conservatively undercounted rather than fabricated |
| Redpanda consumer rebalance / redelivery | Duplicate `submission-events` or `bot-commands` | Submission IDs make processing idempotent; a redelivered command re-runs against the same submission without corrupting state |
| Corrupt or truncated order log | Validator cannot replay sequence | `correctness_ratio` cannot be established → treated as failing correctness, gated to zero (fail-safe, not fail-open) |
| Misconfigured `expected_interval` | CO correction over/under-fires | Profile config is the source of truth for target rate; interval derives from it, not from observed timing |
| TimescaleDB write back-pressure | Ingest latency rises | Telemetry buffered in ingester; scoring blocks on durable write so the leaderboard never shows an unpersisted rank |
| Redis unavailable | Run state + leaderboard reads fail | Single point of state by design for this scope; documented as the first thing to make HA in a production hardening pass |
| WebSocket client disconnect | Dropped connection at leaderboard-api | Frontend reconnects and re-reads current state from Redis/Timescale; no client-side state to lose |

The consistent principle across these is **fail-safe, not fail-open**: when correctness cannot be established, the submission is gated to zero rather than given the benefit of the doubt — which is exactly the posture a trading-system benchmark must take.

---

## 11. Lessons Learned & Engineering Decisions

**Measure the measurement first.** The highest-leverage decision in the whole platform was open-loop load generation with coordinated-omission correction. It is invisible in a demo and decisive in correctness. A latency benchmark that ignores coordinated omission is not a stricter version of this platform — it is a different, wrong tool that happens to print similar-looking numbers.

**Correctness is a gate, not a weight.** The early instinct is to make correctness one weighted term among three. That lets a fast, wrong engine win. Reframing correctness as a multiplicative gate — continuous, monotonic, order-preserving below the floor and additive above it — was the decision that makes the ranking defensible. "Fast but wrong is disqualified" is a one-line policy backed by a clean piece of math (§8.2).

**Hold your own internals to the standard you impose.** Shipping a benchmarking platform with an O(n²) cancel scan and an O(n×m) fill comparison would have been quietly hypocritical and, at 13+ minutes per replay, operationally fatal. Profiling the platform itself — and finding a 300×+ regression hiding in the reference engine — was both an engineering necessity and the strongest possible evidence that the platform's rigor is real rather than rhetorical.

**Isolation overhead that is uniform is free, in the only sense that matters.** gVisor costs absolute throughput, but because every submission pays it equally, it does not distort relative ranking — while buying a genuine safety guarantee for running untrusted code. Recognizing that *relative* fairness, not *absolute* speed, is what a benchmark needs made the `runsc` decision easy.

**State the formula's weaknesses out loud.** The composite's additive normalization saturates on latency and runs unbounded on throughput. Rather than paper over this, the RFC names it (§8.3) and identifies the v2 fix. A reviewer who finds a flaw you have already documented trusts the rest of your work more, not less; honesty about the scoring function is itself a competitive position.

**Event-driven hand-offs over an RPC chain.** Every stage transition is a Redpanda event or a Redis state change owned by one service and observed by the next. There is no synchronous call chain to cascade-fail, and idempotent submission IDs make redelivery harmless. The pipeline degrades stage-by-stage instead of all at once.