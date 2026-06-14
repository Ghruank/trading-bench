# ── Build stage ───────────────────────────────────────────────────────────────
FROM golang:1.22-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-s -w" \
    -trimpath \
    -o upload-api \
    ./cmd/server

# ── Runtime stage ─────────────────────────────────────────────────────────────
# alpine instead of distroless: healthcheck needs /bin/sh + wget, and the
# submissions volume bind-mount needs root write access.
FROM alpine:3.19

COPY --from=builder /build/upload-api /upload-api

EXPOSE 8081

ENTRYPOINT ["/upload-api"]
