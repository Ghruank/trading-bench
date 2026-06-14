# ── Build stage ───────────────────────────────────────────────────────────────
# 1.85+ required: transitive deps (idna_adapter et al.) use edition2024.
FROM rust:1.87 AS builder

# rdkafka cmake-build requires cmake, a C compiler, and SSL headers.
RUN apt-get update && apt-get install -y --no-install-recommends \
    cmake \
    libssl-dev \
    pkg-config \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /build

# Cache Cargo dependencies as a separate layer. The stub main.rs causes Cargo
# to compile all declared crates so the layer is reused on source-only changes.
# Cargo.lock pins the exact versions verified locally.
COPY Cargo.toml Cargo.lock ./
RUN mkdir -p src && printf 'fn main() {}' > src/main.rs && \
    cargo build --release; \
    rm -f target/release/bot-worker target/release/deps/bot_worker*

# Build the real source.
COPY src ./src
RUN touch src/main.rs && cargo build --release

# ── Runtime stage ─────────────────────────────────────────────────────────────
FROM debian:12-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    libssl3 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /build/target/release/bot-worker /bot-worker

ENTRYPOINT ["/bot-worker"]
