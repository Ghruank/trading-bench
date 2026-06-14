# ── Build stage ───────────────────────────────────────────────────────────────
FROM golang:1.22-alpine AS builder

WORKDIR /build

# Download dependencies first so they are cached independently of source changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /build/telemetry-ingester ./cmd/ingester

# ── Final image ───────────────────────────────────────────────────────────────
# The Go binary itself is CGO-free and would run on distroless/static, but the
# correctness validator execs a bind-mounted reference-engine binary that is
# dynamically linked against glibc + libgcc. distroless/cc provides the loader
# and those libs; distroless/static has none. :nonroot is fine — no host
# sockets or writable volumes are touched.
FROM gcr.io/distroless/cc-debian12:nonroot

COPY --from=builder /build/telemetry-ingester /telemetry-ingester

ENTRYPOINT ["/telemetry-ingester"]
