# CueLABS™ standard Makefile — compose-driven local development + terraform deploy.
# Run `make help` to list targets.
.DEFAULT_GOAL := help

DEPS         ?= postgres kafka kafka-init redis seaweedfs
KEY_ID       ?= $(shell date +%Y-%m)
UVICORN_ARGS ?=
.PHONY: help up down build rebuild logs ps restart clean mobile-goldens tf-init tf-plan tf-apply tf-destroy \
        deps-up ticketkey run-common run-statements run-analytics run-web run-web-mock \
        test-common-short test-web-e2e check-dd-version check-env-reads test-env-reads-check verify verify-common verify-statements verify-analytics verify-web

help: ## List available targets
	@grep -E '^[a-zA-Z_-]+:.*## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN{FS=":.*## "};{printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

check-env-reads: ## Fail (exit 3) when a service reads an env name deploy/service-env-reads.json does not list
	@python3 scripts/check-env-reads.py

test-env-reads-check: ## Plant an env read, then require the check to fail on it
	@python3 scripts/check-env-reads.py --self-test

check-dd-version: ## Fail when a Cloud Run deploy in a workflow does not set DD_VERSION
	scripts/check-dd-version.sh

up: ## Build and start the full stack (detached)
	docker compose up --build -d

down: ## Stop and remove the stack
	docker compose down

build: ## Build all service images
	docker compose build

rebuild: ## Rebuild images from scratch (no cache)
	docker compose build --no-cache

logs: ## Follow logs from all services
	docker compose logs -f

ps: ## Show service status
	docker compose ps

restart: ## Restart all services
	docker compose restart

clean: ## Stop the stack and remove volumes + orphans
	docker compose down -v --remove-orphans

mobile-goldens: ## Regenerate mobile CI goldens on Linux when mobile is implemented
	@test -x mobile/flutter/tool/update_goldens.sh || (echo "mobile-goldens is unavailable until mobile/flutter/tool/update_goldens.sh exists" >&2; exit 2)
	cd mobile/flutter && ./tool/update_goldens.sh

tf-init: ## Init terraform (deploy/terraform)
	terraform -chdir=deploy/terraform init

tf-plan: tf-init ## Preview the Kubernetes deployment
	terraform -chdir=deploy/terraform plan

tf-apply: tf-init ## Deploy the helm chart to the kubeconfig cluster
	terraform -chdir=deploy/terraform apply

tf-destroy: ## Tear down the deployed release
	terraform -chdir=deploy/terraform destroy

deps-up: ## Start only the infrastructure (Postgres, Kafka, Redis, SeaweedFS) detached from compose
	docker compose up -d $(DEPS)

api/%/.env:
	cp api/$*/.env.example $@

web/.env.local:
	cp web/.env.example $@

ticketkey: ## Generate an upload-ticket key pair: make ticketkey KEY_ID=2026-10
	cd api/common && go run ./cmd/ticketkey "$(KEY_ID)"

run-common: api/common/.env ## Run api/common natively on :8080 (migrations run at start)
	cd api/common && set -a && . ./.env && set +a && go run ./cmd/server

run-statements: api/statements/.env ## Run api/statements natively on :8081
	cd api/statements && npm install && npm run dev

run-analytics: api/analytics/.env ## Run api/analytics natively on :8082: make run-analytics UVICORN_ARGS=--reload
	cd api/analytics && pip install -r requirements.txt && uvicorn app.main:app $(UVICORN_ARGS) --port 8082

run-web: web/.env.local ## Run the web app on :3000 against the real backend
	cd web && npm install && npm run dev

run-web-mock: ## Run the web app in TEST_MODE on its in-app mock API, no backend needed
	cd web && NEXT_PUBLIC_TEST_MODE=true npm run dev

verify: verify-common verify-statements verify-analytics verify-web ## Run every service's tests and checks

verify-common: ## Vet and test api/common
	cd api/common && go vet ./... && go test ./...

test-common-short: ## Vet and test api/common, skipping the Postgres integration test
	cd api/common && go vet ./... && go test -short ./...

verify-statements: ## Typecheck, lint and test api/statements
	cd api/statements && npm run typecheck && npm run lint && npm test

verify-analytics: ## Install the test requirements, then test and lint api/analytics
	cd api/analytics && pip install -r requirements.txt pytest pytest-asyncio ruff && pytest && ruff check .

verify-web: ## Lint, typecheck and test the web app
	cd web && npm run lint && npm run typecheck && npm test

test-web-e2e: ## Run the web end-to-end suite
	cd web && npm run test:e2e
