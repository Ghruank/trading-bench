# sandbox-runner

**Language:** Go  
**Role:** Manages the lifecycle of gVisor-sandboxed containers that run participant-submitted matching engines.

## Responsibilities

- Consume build-and-run jobs from a Redpanda topic published by `upload-api`.
- Pull the artifact from object storage, compile it if necessary (inside a build container), and produce a runnable image.
- Launch the compiled engine inside a gVisor (`runsc`) sandbox with:
  - CPU and memory limits
  - No outbound network access (only internal benchmark network)
  - Read-only filesystem except for a scratch tmpfs
  - seccomp + gVisor syscall filtering
- Expose a stable internal hostname/port for the engine so `bot-worker` instances can reach it.
- Monitor engine health; restart on crash up to a configured retry limit.
- Publish lifecycle events (started, crashed, finished) back to Redpanda.
- Garbage-collect containers after a benchmark run completes or times out.

## Sandbox Constraints

| Resource | Limit |
|---|---|
| CPU | 2 cores |
| Memory | 1 GiB |
| Wall-clock runtime | 10 minutes per run |
| Network | internal benchmark network only |
| Filesystem | read-only root + 256 MiB tmpfs |

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `REDPANDA_BROKERS` | `localhost:9092` | Broker list |
| `STORAGE_BUCKET` | — | Where to fetch artifacts |
| `SANDBOX_NETWORK` | `bench-internal` | Docker network for engine containers |
| `RUNSC_BINARY` | `/usr/local/bin/runsc` | Path to gVisor runtime |
| `MAX_RETRIES` | `3` | Restart attempts before marking failed |

## Local Dev

```bash
# gVisor must be installed on the host
go run ./cmd/runner
```
