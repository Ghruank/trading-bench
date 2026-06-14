COMPOSE := docker compose -f infra/docker-compose.yml

.PHONY: up down build test lint fmt proto help \
        up-infra logs ps \
        dev-up dev-down dev-logs \
        build-services \
        build-upload-api build-sandbox-runner build-bot-coordinator \
        build-bot-worker build-telemetry-ingester build-correctness-validator \
        build-leaderboard-api build-reference-engine build-frontend \
        test-submit run-benchmark watch-telemetry \
        check-score check-leaderboard \
        open-leaderboard demo \
        k3s-apply k3s-status k3s-scale-bots

# ── Local dev infrastructure ─────────────────────────────────────────────────

dev-up: build-reference-engine ## Start full local dev stack (infra + application services)
	@mkdir -p infra/submissions && chmod 777 infra/submissions
	@# Write the absolute host path into infra/.env so docker-compose can
	@# substitute $${HOST_SUBMISSIONS_DIR} for the sandbox-runner service.
	@# The Docker daemon resolves bind-mount sources on the host filesystem,
	@# so this must be the real host path, not the container-internal one.
	@printf 'HOST_SUBMISSIONS_DIR=%s/infra/submissions\n' "$$(pwd)" > infra/.env
	$(COMPOSE) up -d
	@echo ""
	@echo "  Redpanda Kafka API  → localhost:9092"
	@echo "  Redpanda Admin      → localhost:9644"
	@echo "  Redpanda HTTP proxy → localhost:8082"
	@echo "  Redpanda Console    → http://localhost:8080"
	@echo "  TimescaleDB         → localhost:5432  (db=benchmarks user=bench)"
	@echo "  Redis               → localhost:6379"
	@echo "  upload-api          → http://localhost:8081"

dev-down: ## Stop and remove dev infrastructure containers and volumes
	$(COMPOSE) down -v

dev-logs: ## Tail logs for all dev infrastructure services
	$(COMPOSE) logs -f

# ── Full stack (application services + infra) ─────────────────────────────────

up: ## Start all services (builds images if needed)
	$(COMPOSE) up --build -d

up-infra: ## Start only infrastructure services (Redpanda, TimescaleDB, Redis)
	$(COMPOSE) up -d redpanda timescaledb redis

down: ## Stop and remove all containers
	$(COMPOSE) down -v

logs: ## Tail logs for all services
	$(COMPOSE) logs -f

ps: ## Show running containers
	$(COMPOSE) ps

# ── Build ────────────────────────────────────────────────────────────────────

build: ## Build all service Docker images
	$(COMPOSE) build

build-services: ## Build only upload-api and sandbox-runner images
	$(COMPOSE) build upload-api sandbox-runner

build-upload-api:
	$(COMPOSE) build upload-api

build-sandbox-runner:
	$(COMPOSE) build sandbox-runner

build-bot-coordinator:
	$(COMPOSE) build bot-coordinator

build-bot-worker:
	$(COMPOSE) build bot-worker

build-telemetry-ingester:
	$(COMPOSE) build telemetry-ingester

build-correctness-validator:
	$(COMPOSE) build correctness-validator

build-leaderboard-api:
	$(COMPOSE) build leaderboard-api

build-reference-engine: ## Build the reference-engine release binary (bind-mounted into telemetry-ingester)
	cd services/reference-engine && cargo build --release

build-frontend:
	$(COMPOSE) build leaderboard-frontend

# ── Test ─────────────────────────────────────────────────────────────────────

test: test-go test-rust test-frontend ## Run all tests

test-go: ## Run Go service tests
	@echo "==> Testing Go services"
	go test ./services/upload-api/...
	go test ./services/sandbox-runner/...
	go test ./services/correctness-validator/...
	go test ./services/leaderboard-api/...

test-rust: ## Run Rust service tests
	@echo "==> Testing Rust services"
	cargo test --manifest-path services/bot-coordinator/Cargo.toml
	cargo test --manifest-path services/bot-worker/Cargo.toml
	cargo test --manifest-path services/reference-engine/Cargo.toml

test-frontend: ## Run SvelteKit tests
	@echo "==> Testing frontend"
	cd frontend/leaderboard && npm test

# ── Lint & Format ────────────────────────────────────────────────────────────

lint: lint-go lint-rust lint-frontend ## Lint all code

lint-go:
	golangci-lint run ./services/upload-api/... ./services/sandbox-runner/... \
	  ./services/correctness-validator/... ./services/leaderboard-api/...

lint-rust:
	cargo clippy --manifest-path services/bot-coordinator/Cargo.toml -- -D warnings
	cargo clippy --manifest-path services/bot-worker/Cargo.toml -- -D warnings
	cargo clippy --manifest-path services/reference-engine/Cargo.toml -- -D warnings

lint-frontend:
	cd frontend/leaderboard && npm run lint

fmt: fmt-go fmt-rust fmt-frontend ## Auto-format all code

fmt-go:
	gofmt -w services/upload-api services/sandbox-runner \
	  services/correctness-validator services/leaderboard-api

fmt-rust:
	cargo fmt --manifest-path services/bot-coordinator/Cargo.toml
	cargo fmt --manifest-path services/bot-worker/Cargo.toml
	cargo fmt --manifest-path services/reference-engine/Cargo.toml

fmt-frontend:
	cd frontend/leaderboard && npm run format

# ── Protobuf ─────────────────────────────────────────────────────────────────

proto: ## Regenerate protobuf bindings for all services
	@echo "==> Regenerating protobuf"
	@# Add protoc invocations here once proto files are defined

# ── Smoke test ───────────────────────────────────────────────────────────────

# Creates a minimal Rust submission zip, POSTs it to upload-api, then polls
# the status endpoint every 2 s until the container reaches running|failed or
# 30 iterations elapse.  Requires: zip, curl.
TEST_ARCHIVE := /tmp/trading-bench-test.zip
TEST_SRC     := /tmp/trading-bench-test

test-submit: ## Submit a test Rust archive to upload-api and poll status
	@echo "==> Building test archive"
	@rm -rf $(TEST_SRC) && mkdir -p $(TEST_SRC)/src
	@printf 'fn main() {\n    println!("hello from test contestant");\n}\n' \
		> $(TEST_SRC)/src/main.rs
	@printf '[package]\nname = "solution"\nversion = "0.1.0"\nedition = "2021"\n\n[[bin]]\nname = "solution"\npath = "src/main.rs"\n' \
		> $(TEST_SRC)/Cargo.toml
	@cd /tmp && zip -qr $(TEST_ARCHIVE) trading-bench-test/
	@echo "==> Submitting to http://localhost:8081/api/v1/submit"
	@RESP=$$(curl -sf -X POST http://localhost:8081/api/v1/submit \
		-F "file=@$(TEST_ARCHIVE)" \
		-F "language=rust" \
		-F "contestant_id=dev-test") \
	|| { echo "ERROR: upload-api not reachable (is 'make dev-up' running?)"; exit 1; }; \
	echo "  $$RESP"; \
	ID=$$(echo "$$RESP" | grep -o '"submission_id":"[^"]*"' | cut -d'"' -f4); \
	[ -z "$$ID" ] && { echo "ERROR: could not parse submission_id from response"; exit 1; }; \
	echo "==> Polling http://localhost:8081/api/v1/submit/$$ID/status (Ctrl-C to abort)"; \
	i=0; \
	while [ $$i -lt 30 ]; do \
		sleep 2; \
		i=$$((i+1)); \
		STATUS=$$(curl -sf "http://localhost:8081/api/v1/submit/$$ID/status" 2>/dev/null || echo '{}'); \
		STATE=$$(echo "$$STATUS" | grep -o '"status":"[^"]*"' | cut -d'"' -f4); \
		echo "  [$$i] $$STATE  $$STATUS"; \
		case "$$STATE" in running|failed|completed) break ;; esac; \
	done

# ── Benchmark helpers ────────────────────────────────────────────────────────

# Dummy port used when triggering a benchmark manually. Override with PORT=xxx
# to point the bot fleet at a real server (e.g. the sample exchange running
# locally: PORT=8079).
PORT ?= 18080

run-benchmark: ## Manually trigger a benchmark: make run-benchmark SUBID=xxx [PORT=8079]
	@[ -n "$(SUBID)" ] || { echo "ERROR: usage: make run-benchmark SUBID=<submission-id> [PORT=<port>]"; exit 1; }
	@docker exec redis redis-cli SET "submission:$(SUBID)" \
		'{"submission_id":"$(SUBID)","status":"running","message":"manual trigger","host_port":$(PORT)}'
	@echo "==> submission:$(SUBID) set to running with host_port=$(PORT)"
	@echo "==> bot-coordinator will pick it up within 3s; watch with:"
	@echo "      docker compose -f infra/docker-compose.yml logs -f bot-coordinator"
	@echo "      make watch-telemetry"

watch-telemetry: ## Tail the bot-telemetry topic in Redpanda
	docker exec -it redpanda rpk topic consume bot-telemetry --brokers localhost:9092

# ── Score / leaderboard helpers ──────────────────────────────────────────────

check-score: ## Show a submission's score breakdown: make check-score SUBID=xxx
	@[ -n "$(SUBID)" ] || { echo "ERROR: usage: make check-score SUBID=<submission-id>"; exit 1; }
	@docker exec redis redis-cli EXISTS "score:$(SUBID)" | grep -q '^1$$' \
		|| { echo "No score found for '$(SUBID)' (key score:$(SUBID) missing). Has it been scored yet?"; exit 1; }
	@echo "==> Score breakdown for $(SUBID)"
	@docker exec redis redis-cli HGETALL "score:$(SUBID)" \
		| awk 'NR%2{f=$$0; next} {printf "  %-20s %s\n", f, $$0}'
	@RANK=$$(docker exec redis redis-cli ZREVRANK leaderboard "$(SUBID)"); \
	 SCORE=$$(docker exec redis redis-cli ZSCORE leaderboard "$(SUBID)"); \
	 if [ -n "$$RANK" ]; then \
		printf "  %-20s #%s (score %s)\n" "leaderboard rank" "$$((RANK+1))" "$$SCORE"; \
	 else \
		printf "  %-20s %s\n" "leaderboard rank" "unranked"; \
	 fi

check-leaderboard: ## Show the top 10 leaderboard entries by composite score
	@echo "==> Leaderboard (top 10 by composite score)"
	@if [ "$$(docker exec redis redis-cli ZCARD leaderboard)" = "0" ]; then \
		echo "  (leaderboard is empty — no submissions scored yet)"; \
	 else \
		docker exec redis redis-cli ZREVRANGE leaderboard 0 9 WITHSCORES \
			| awk 'NR%2{m=$$0; next} {printf "  %2d. %-40s %s\n", ++i, m, $$0}'; \
	 fi

# ── Demo / frontend ──────────────────────────────────────────────────────────

open-leaderboard: ## Open the leaderboard dashboard (http://localhost:3000)
	@echo "==> Leaderboard dashboard: http://localhost:3000"
	@xdg-open http://localhost:3000 >/dev/null 2>&1 \
		|| open http://localhost:3000 >/dev/null 2>&1 \
		|| echo "    (open it manually)"

demo: dev-up ## Full demo: bring up stack, submit a sample run, open the dashboard
	@echo "==> Waiting 10s for services to become ready..."
	@sleep 10
	@echo "==> Submitting sample-exchange.zip (contestant_id=demo)"
	@curl -sf -X POST http://localhost:8081/api/v1/submit \
		-F "file=@infra/test-fixtures/sample-exchange.zip" \
		-F "language=go" \
		-F "contestant_id=demo" \
		&& echo "" \
		|| echo "  submit failed — is upload-api up yet? check: make ps"
	@$(MAKE) open-leaderboard
	@echo ""
	@echo "==> Watch the run complete live at http://localhost:3000"

# ── K3s deployment ───────────────────────────────────────────────────────────

k3s-apply: ## Apply all K3s manifests (kubectl apply -k infra/k3s/)
	kubectl apply -k infra/k3s/

k3s-status: ## Show all resources in the trading-bench namespace
	kubectl get all -n trading-bench

k3s-scale-bots: ## Scale the bot fleet: make k3s-scale-bots N=8
	@[ -n "$(N)" ] || { echo "ERROR: usage: make k3s-scale-bots N=<replicas>"; exit 1; }
	kubectl scale deployment bot-worker -n trading-bench --replicas=$(N)

# ── Help ─────────────────────────────────────────────────────────────────────

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
	  | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-30s\033[0m %s\n", $$1, $$2}'

.DEFAULT_GOAL := help
