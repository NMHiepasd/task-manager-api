# Local Development & Testing Guide

## Prerequisites

- **Go** `1.26+` (toolchain pinned in [`go.mod`](../go.mod))
- **Docker & Docker Compose** (for PostgreSQL, Redis, MinIO, and Testcontainers integration tests)
- **Tools:** `golangci-lint` v2, `sqlc`, `swag` (for lint, SQL codegen, and OpenAPI docs)

---

## Local Development Workflow

1. Copy environment defaults and start backing services (PostgreSQL, Redis, MinIO):
   ```bash
   cp .env.example .env
   make docker-up
   ```
2. Apply database migrations:
   ```bash
   make migrate-up
   ```
3. Run the API locally:
   ```bash
   make run
   ```
4. Regenerate code/docs after editing SQL or handler annotations (never hand-edit `internal/repository/*.sql.go` or `docs/swagger/*`):
   ```bash
   make sqlc
   make swagger
   ```

---

## Testing Tiers

```bash
# Unit tests (fast)
make test

# Unit tests with race detector
make test-race

# Real PostgreSQL integration tests via Testcontainers (requires Docker)
make test-integration

# Fuzz tests for cursor pagination decoding
make test-fuzz

# OpenAPI contract & property-based fuzzing via Schemathesis
make schemathesis

# k6 concurrent load test
make load-test

# Linter (golangci-lint + gosec)
make lint
```

---

## `Makefile` Reference

| Target | Description |
| :--- | :--- |
| `make run` | Run API server locally |
| `make build` | Compile optimized production binary into `bin/` |
| `make test` | Run fast unit tests (`-short`) |
| `make test-race` | Run unit tests with `-race` detection |
| `make test-integration` | Execute integration tests against real PostgreSQL via Testcontainers |
| `make test-fuzz` | Run property fuzz tests on cursor decoding |
| `make bench` | Run microbenchmarks on hot paths |
| `make load-test` | Execute k6 load test (`scripts/k6/load-test.js`) |
| `make schemathesis` | Run OpenAPI contract fuzz tests |
| `make cover` | Generate HTML code coverage report |
| `make lint` | Run `golangci-lint` |
| `make swagger` | Regenerate OpenAPI docs in `docs/swagger/` |
| `make migrate-up` | Apply pending database migrations |
| `make migrate-down` | Roll back the most recent migration |
| `make sqlc` | Regenerate type-safe Go repository code from `queries/` |
| `make docker-up` | Start local development backing containers |
| `make docker-down` | Stop local development containers |
