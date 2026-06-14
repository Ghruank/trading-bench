# ── Build stage ───────────────────────────────────────────────────────────────
FROM golang:1.22-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /build/leaderboard-api ./cmd/server

# ── Final image ───────────────────────────────────────────────────────────────
# Pure-Go binary (gorilla/websocket, go-redis, kafka-go, pgx are all CGO-free),
# so static distroless is sufficient. :nonroot — no host sockets/volumes touched.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /build/leaderboard-api /leaderboard-api

EXPOSE 8090

ENTRYPOINT ["/leaderboard-api"]
