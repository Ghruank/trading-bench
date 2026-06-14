FROM golang:1.22-alpine AS builder

WORKDIR /build

# Download dependencies first so they are cached independently of source changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /build/sandbox-runner ./cmd/runner

# ── Final image ───────────────────────────────────────────────────────────────
# Using the root-tagged distroless image (not :nonroot) so the process has
# permission to dial /var/run/docker.sock (owned root:docker, mode 660).
FROM gcr.io/distroless/static-debian12

COPY --from=builder /build/sandbox-runner /sandbox-runner

EXPOSE 8082

ENTRYPOINT ["/sandbox-runner"]
