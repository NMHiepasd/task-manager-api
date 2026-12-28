.PHONY: help run build test test-race test-integration test-fuzz test-migrations bench load-test schemathesis cover lint swagger migrate-up migrate-down db-roles sqlc docker-up docker-down demo trace-demo

# Default target
.DEFAULT_GOAL := help

# Database configuration variables
DB_URL ?= postgres://taskmgr_app:taskmgr_app_dev@localhost:5432/task_manager?sslmode=disable
MIGRATE_DB_URL ?= postgres://postgres:postgres@localhost:5432/task_manager?sslmode=disable
DB_CONTAINER ?= task_manager_db

help: ## Show this help message
	@echo "Usage: make [target]"
	@echo ""
	@echo "Available targets:"
	@echo "  run               Run the application locally"
	@echo "  build             Build the binary executable into bin/"
	@echo "  test              Run fast unit tests"
	@echo "  test-race         Run unit tests with race detection"
	@echo "  test-integration  Run repository integration tests with testcontainers"
	@echo "  test-fuzz         Run fuzz tests on cursor pagination"
	@echo "  schemathesis      Run OpenAPI contract & property-based fuzz tests via Schemathesis"
	@echo "  cover             Generate test coverage profile and HTML report"
	@echo "  lint              Run golangci-lint on the codebase"
	@echo "  swagger           Generate Swagger OpenAPI documentation"
	@echo "  migrate-up        Apply all pending database migrations"
	@echo "  migrate-down      Rollback the most recent database migration"
	@echo "  db-roles          Provision/update taskmgr_app and backup_ro DB roles idempotently"
	@echo "  sqlc              Generate type-safe Go database code from SQL queries"
	@echo "  docker-up         Start Docker containers (PostgreSQL, Adminer)"
	@echo "  docker-down       Stop and remove Docker containers"
	@echo "  demo              Boot demo stack, migrate, seed sample data, and print URLs"
	@echo "  trace-demo        Boot Jaeger tracing overlay, trigger task -> webhook trace, and print Jaeger URL"

run: ## Run the API server locally
	go run ./cmd/api

build: ## Build API binary
	go build -ldflags="-w -s" -o bin/api ./cmd/api

test: ## Run unit tests
	go test -v -short ./...

test-race: ## Run unit tests with race detector
	go test -v -race -short ./...

test-integration: ## Run integration tests with Testcontainers
	go test -v -tags=integration -timeout 180s ./...

test-fuzz: ## Run fuzz tests
	go test -fuzz=FuzzDecodeCursor -fuzztime=5s ./pkg/pagination/...

bench: ## Run microbenchmarks on hot paths
	go test -bench ".*" -benchmem -run NONE ./pkg/pagination ./pkg/token ./internal/cache

load-test: ## Run k6 load testing script
	k6 run scripts/k6/load-test.js

schemathesis: ## Run automated OpenAPI contract and fuzz testing via Schemathesis
	bash scripts/run-schemathesis.sh

cover: ## Generate test coverage report
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated at coverage.html"

lint: ## Run golangci-lint
	MSYS_NO_PATHCONV=1 docker run --rm -v "${PWD}:/app" -w //app golangci/golangci-lint:latest golangci-lint run ./...

swagger: ## Generate Swagger API documentation
	swag init -g cmd/api/main.go -o docs/swagger --parseInternal --parseDependency

migrate-up: ## Run database migrations up
	@for file in $$(ls -1 migrations/*.up.sql | sort); do \
		echo "Applying $$file..."; \
		docker exec -i $(DB_CONTAINER) psql -U $${DB_USER:-postgres} -d $${DB_NAME:-task_manager} -v ON_ERROR_STOP=1 < $$file; \
	done

migrate-down: ## Rollback migrations
	@for file in $$(ls -1 migrations/*.down.sql | sort -r); do \
		echo "Rolling back $$file..."; \
		docker exec -i $(DB_CONTAINER) psql -U $${DB_USER:-postgres} -d $${DB_NAME:-task_manager} -v ON_ERROR_STOP=1 < $$file; \
	done

db-roles: ## Provision/update taskmgr_app and backup_ro DB roles idempotently
	docker exec $(DB_CONTAINER) bash /docker-entrypoint-initdb.d/01-init-roles.sh

test-migrations: ## Test schema migrations up, down, and up again
	bash scripts/test-migrations.sh "$(MIGRATE_DB_URL)"

sqlc: ## Generate type-safe Go code with sqlc
	MSYS_NO_PATHCONV=1 docker run --rm -v "${PWD}:/src" -w //src sqlc/sqlc:latest generate

encrypt-webhook-secrets: ## Encrypt legacy plaintext webhook secrets in database
	go run ./cmd/tool encrypt-webhook-secrets

docker-up: ## Start Docker services
	docker compose up -d

docker-down: ## Stop Docker services
	docker compose down

demo: ## Boot demo stack, migrate, seed sample data, and print URLs
	bash scripts/demo.sh

trace-demo: ## Boot Jaeger tracing overlay, trigger task -> webhook trace, and print Jaeger URL
	bash scripts/trace-demo.sh
