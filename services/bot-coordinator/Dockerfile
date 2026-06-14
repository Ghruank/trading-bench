# ── Build stage ───────────────────────────────────────────────────────────────
# 1.85+ required: transitive deps (idna_adapter et al.) use edition2024.
FROM rust:1.87 AS builder

# rdkafka builds librdkafka from source: needs a C toolchain + ssl headers.
RUN apt-get update && apt-get install -y --no-install-recommends \
    cmake \
    libssl-dev \
    pkg-config \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /build

# Cache dependency compilation as its own layer. Cargo.lock pins the exact
# versions verified locally so the container can't resolve newer crates.
COPY Cargo.toml Cargo.lock ./
RUN mkdir -p src && printf 'fn main() {}' > src/main.rs && \
    cargo build --release; \
    rm -f target/release/bot-coordinator target/release/deps/bot_coordinator*

COPY src ./src
RUN touch src/main.rs && cargo build --release

# ── Runtime stage ─────────────────────────────────────────────────────────────
FROM debian:12-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    libssl3 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /build/target/release/bot-coordinator /bot-coordinator

ENTRYPOINT ["/bot-coordinator"]
