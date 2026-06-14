# upload-api

**Language:** Go  
**Role:** HTTP API that accepts matching engine code submissions from participants.

## Responsibilities

- Expose a REST endpoint (`POST /submit`) that receives an archive (tar.gz or zip) of
  either **source code** (`go`, `rust`, `cpp`) or a **pre-compiled binary** (`binary`).
- Validate the submission payload (size limits, allowed languages, manifest presence).
- Store the artifact in object storage (S3-compatible / local volume in dev).
- Record submission metadata in PostgreSQL (participant ID, timestamp, artifact ref, status).
- Enqueue a build-and-run job by publishing a message to Redpanda so `sandbox-runner` picks it up.
- Expose status polling (`GET /submission/{id}`) so participants can track build/run progress.

## Key Endpoints

| Method | Path | Description |
|---|---|---|
| `POST` | `/submit` | Upload a source **or** pre-compiled-binary archive |
| `GET` | `/submission/{id}` | Poll submission status |
| `GET` | `/healthz` | Liveness probe |

## Submission languages

The `language` form field must be one of `go`, `rust`, `cpp`, or `binary`.

- **Source code** (`go`, `rust`, `cpp`) is compiled by `sandbox-runner` in an isolated
  build container, then deployed into the gVisor sandbox.
- **Pre-compiled binary** (`binary`) **skips the build container**: the archive must
  contain a single Linux executable named `submission` or `main`, which is deployed
  directly into the gVisor sandbox. It still runs under `runsc` with the same resource
  limits, network isolation, and health-check gating as a compiled submission.

## Configuration (env vars)

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `DB_URL` | — | PostgreSQL connection string |
| `STORAGE_BUCKET` | — | S3 bucket / local path for artifacts |
| `REDPANDA_BROKERS` | `localhost:9092` | Broker list |
| `MAX_UPLOAD_BYTES` | `52428800` | 50 MB upload cap |

## Local Dev

```bash
go run ./cmd/server
```
