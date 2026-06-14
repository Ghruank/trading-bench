# upload-api

**Language:** Go  
**Role:** HTTP API that accepts matching engine code submissions from participants.

## Responsibilities

- Expose a REST endpoint (`POST /submit`) that receives a source archive (tar.gz or zip).
- Validate the submission payload (size limits, allowed languages, manifest presence).
- Store the artifact in object storage (S3-compatible / local volume in dev).
- Record submission metadata in PostgreSQL (participant ID, timestamp, artifact ref, status).
- Enqueue a build-and-run job by publishing a message to Redpanda so `sandbox-runner` picks it up.
- Expose status polling (`GET /submission/{id}`) so participants can track build/run progress.

## Key Endpoints

| Method | Path | Description |
|---|---|---|
| `POST` | `/submit` | Upload a source archive |
| `GET` | `/submission/{id}` | Poll submission status |
| `GET` | `/healthz` | Liveness probe |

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
