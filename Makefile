.PHONY: up down build restart logs ps migrate seed shell test lint tidy

# ── Dev cluster ───────────────────────────────────────────────────────────────
up:
	docker compose up -d --build
	@echo "✅  Stack started — http://localhost:8080/v1/health"

down:
	docker compose down -v

restart:
	docker compose restart orchestrator

build:
	docker compose build --no-cache orchestrator

logs:
	docker compose logs -f orchestrator

ps:
	docker compose ps

# ── Database ──────────────────────────────────────────────────────────────────
migrate:
	docker compose run --rm migrate

seed:
	docker compose exec postgres psql -U laundry_app -d laundryos \
	  -f /seeds/000001_reference_data.up.sql

shell-db:
	docker compose exec postgres psql -U laundry_app -d laundryos

# ── Dev helpers ───────────────────────────────────────────────────────────────
shell:
	docker compose exec orchestrator sh

run-local:
	cd orchestrator && \
	  DB_PASSWORD=localdev \
	  REDIS_PASSWORD=localdev \
	  RAZORPAY_KEY_SECRET=rzp_test_placeholder \
	  go run ./cmd/server

# ── Go tooling ────────────────────────────────────────────────────────────────
tidy:
	cd shared && go mod tidy
	cd orchestrator && go mod tidy

lint:
	cd orchestrator && go vet ./...

test:
	cd orchestrator && go test ./... -timeout 30s

# ── Infra setup ───────────────────────────────────────────────────────────────
register-debezium:
	curl -s -X POST http://localhost:8083/connectors \
	  -H 'Content-Type: application/json' \
	  -d @infrastructure/redpanda/debezium-connector.json | jq .

check-topics:
	docker compose exec redpanda rpk topic list

health:
	curl -s http://localhost:8080/v1/health | jq .

# ── Secrets scaffold ──────────────────────────────────────────────────────────
secrets:
	@mkdir -p secrets
	@echo '{}' > secrets/firebase-sa.json
	@echo "⚠️  secrets/firebase-sa.json created — replace with real Firebase service account"
