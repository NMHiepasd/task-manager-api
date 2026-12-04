# Task Manager REST API

[![Go Report Card](https://goreportcard.com/badge/github.com/NMHiepasd/task-manager-api)](https://goreportcard.com/report/github.com/NMHiepasd/task-manager-api)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![OpenAPI Spec](https://img.shields.io/badge/OpenAPI-3.0%20%2F%20Swagger-green.svg)](docs/swagger/swagger.json)

Hardened **single-node** Task Manager REST API built in Go adhering to **Clean Architecture** principles, strict **RFC 9457 Problem Details for HTTP APIs**, **OWASP Security Hardening**, **Keyset Cursor-based Pagination**, **Full-Text Search (GIN)**, and comprehensive multi-tier testing (**Testcontainers**, **Fuzzing**, **Race detection**). See **[`docs/production-readiness.md`](docs/production-readiness.md)** for the single-node production checklist and known non-HA limitations.

---

## Table of Contents

- [Features](#features)
- [Architecture & Tech Stack](#architecture--tech-stack)
  - [Clean Architecture Flow](#clean-architecture-flow)
  - [Database Entity-Relationship Diagram (ERD)](#database-entity-relationship-diagram-erd)
  - [Project Directory Layout](#project-directory-layout)
- [API Documentation & Swagger UI](#api-documentation--swagger-ui)
- [Getting Started](#getting-started)
  - [Prerequisites](#prerequisites)
  - [Environment Configuration](#environment-configuration)
  - [Quickstart with Docker](#quickstart-with-docker)
  - [Local Development Setup](#local-development-setup)
- [Observability & Monitoring](#observability--monitoring)
- [Background Jobs & Task Scheduling (`asynq`)](#background-jobs--task-scheduling-asynq)
- [Task Access & Authorization Policy](#task-access--authorization-policy)
- [Event-Driven Webhook System](#event-driven-webhook-system)
- [Testing Strategy](#testing-strategy)
- [Available Commands (`Makefile`)](#available-commands-makefile)
- [Architecture Decision Records (ADR)](#architecture-decision-records-adr)
- [License](#license)

---

## Features

- **Clean Architecture & Separation of Concerns**: Handler $\to$ Service $\to$ Repository $\to$ Database.
- **Interactive OpenAPI 3.0 / Swagger UI**: Fully typed and accessible at `/swagger/index.html`.
- **RFC 9457 Problem Details**: Standardized structured JSON error payloads (`application/problem+json`).
- **OWASP Security Hardening**: Strict Content Security Policy (CSP), HSTS, X-Frame-Options, X-Content-Type-Options, Referrer-Policy, and CORS allowlisting.
- **In-Memory Token Bucket Rate Limiting**: Per-client IP rate limiter for public authentication endpoints.
- **Anti-IDOR & Information Leak Protection**: Returns `404 Not Found` (instead of `403 Forbidden`) when accessing or mutating resources not owned by the tenant.
- **Database Connection Pooling & Transactions**: High-performance connection pooling via `jackc/pgx/v5` with explicit transactional scope helper `WithTx`.
- **Keyset Cursor Pagination & Full-Text Search**: Scalable Base64 cursor pagination (`(created_at, id)`) and PostgreSQL `tsvector`/GIN full-text search.
- **Event-Driven Webhooks & HMAC Signatures**: Real-time event delivery via Asynq background queues with anti-SSRF protections, strict secret policy (minimum 32 characters or auto-generated 24-byte crypto random), write-only secret disclosure, and replay-resistant Webhook V2 signing. See **[`docs/webhooks.md`](docs/webhooks.md)**.
- **Multi-tier Automated Testing**:
  - Unit tests with `go test -short`.
  - Integration tests using real PostgreSQL instances with **Testcontainers-Go**.
  - Fuzz tests for binary-level cursor decoding robustness.
  - Race condition detection (`-race`) and goroutine leak detection (`go.uber.org/goleak`).

---

## Architecture & Tech Stack

- **Language**: Go 1.24+
- **HTTP Engine**: [Gin](https://github.com/gin-gonic/gin) (Radix tree router, validation, middlewares)
- **Database**: PostgreSQL 16+
- **Database Driver & Pool**: [pgx/v5](https://github.com/jackc/pgx)
- **Type-Safe SQL Compilation**: [sqlc](https://sqlc.dev/)
- **Documentation**: [swaggo/swag](https://github.com/swaggo/swag) & [gin-swagger](https://github.com/swaggo/gin-swagger)
- **Testing Containers**: [testcontainers-go](https://golang.testcontainers.org/)
- **Linting & Code Quality**: [golangci-lint](https://golangci-lint.run/)

### Clean Architecture Flow

```mermaid
flowchart LR
    Client([HTTP Client]) -->|Request| MW[Middlewares<br/>Logger, CORS, RateLimit, Auth]
    MW -->|c.Context| H[Handler Layer<br/>HTTP Controllers & DTOs]
    H -->|Input DTOs| S[Service Layer<br/>Business Logic & Transactions]
    S -->|Domain Models| R[Repository Layer<br/>sqlc & pgxpool.Pool]
    R -->|SQL Queries| DB[(PostgreSQL 16)]
    DB -.->|Result Sets| R
    R -.->|Entities| S
    S -.->|Response DTOs| H
    H -.->|JSON / RFC 9457| Client
```

### Database Entity-Relationship Diagram (ERD)

```mermaid
erDiagram
    USERS ||--o{ PROJECTS : "owns (owner_id)"
    USERS ||--o{ TASKS : "creates (creator_id)"
    USERS ||--o{ TASKS : "assigned (assignee_id)"
    USERS ||--o{ TAGS : "creates (user_id)"
    USERS ||--o{ REFRESH_TOKENS : "issues (user_id)"
    USERS ||--o{ IDEMPOTENCY_KEYS : "scopes (user_id)"
    USERS ||--o{ WEBHOOKS : "configures (user_id)"
    PROJECTS ||--o{ TASKS : "contains"
    PROJECTS ||--o{ PROJECT_MEMBERS : "collaborates"
    USERS ||--o{ PROJECT_MEMBERS : "joined as"
    TASKS ||--o{ TASK_TAGS : "tagged with"
    TAGS ||--o{ TASK_TAGS : "applied to"
    TASKS ||--o{ TASK_COMMENTS : "has"
    USERS ||--o{ TASK_COMMENTS : "authors"
    TASKS ||--o{ TASK_ATTACHMENTS : "attaches"
    USERS ||--o{ TASK_ATTACHMENTS : "uploads"
    WEBHOOKS ||--o{ WEBHOOK_DELIVERIES : "records"

    USERS {
        uuid id PK
        varchar email UK
        varchar password_hash
        varchar full_name
        varchar role
        timestamptz created_at
        timestamptz updated_at
    }

    PROJECTS {
        uuid id PK
        uuid owner_id FK
        varchar name
        text description
        varchar status
        timestamptz created_at
        timestamptz updated_at
    }

    TASKS {
        uuid id PK
        uuid creator_id FK
        uuid assignee_id FK
        uuid project_id FK
        varchar title
        text description
        varchar status
        varchar priority
        date due_date
        tsvector search_vector
        int version
        timestamptz deleted_at
        timestamptz created_at
        timestamptz updated_at
    }

    TAGS {
        uuid id PK
        uuid user_id FK
        varchar name
        varchar color
        timestamptz created_at
    }

    TASK_TAGS {
        uuid task_id PK,FK
        uuid tag_id PK,FK
    }

    PROJECT_MEMBERS {
        uuid id PK
        uuid project_id FK
        uuid user_id FK
        varchar role
        timestamptz created_at
        timestamptz updated_at
    }

    TASK_COMMENTS {
        uuid id PK
        uuid task_id FK
        uuid user_id FK
        text content
        timestamptz created_at
        timestamptz updated_at
    }

    TASK_ATTACHMENTS {
        uuid id PK
        uuid task_id FK
        uuid user_id FK
        varchar file_name
        bigint file_size
        varchar content_type
        varchar storage_key UK
        timestamptz created_at
    }

    REFRESH_TOKENS {
        uuid id PK
        uuid user_id FK
        varchar token_hash UK
        timestamptz expires_at
        timestamptz revoked_at
        timestamptz created_at
        timestamptz updated_at
    }

    IDEMPOTENCY_KEYS {
        varchar key PK
        uuid user_id FK
        int response_status
        jsonb response_headers
        bytea response_body
        timestamptz expires_at
        timestamptz created_at
    }

    WEBHOOKS {
        uuid id PK
        uuid user_id FK
        varchar url
        varchar secret
        text_array events
        boolean is_active
        timestamptz created_at
        timestamptz updated_at
    }

    WEBHOOK_DELIVERIES {
        uuid id PK
        uuid webhook_id FK
        varchar event
        jsonb payload
        int response_status
        text response_body
        int execution_time_ms
        text error_message
        timestamptz delivered_at
    }
```

### Project Directory Layout

```
task-manager-api/
├── cmd/
│   └── api/
│       └── main.go              # Application entrypoint, dependency wiring, graceful shutdown
├── internal/
│   ├── config/                  # Environment variable configuration (caarlos0/env)
│   ├── database/                # pgx connection pooling and database health check
│   ├── domain/                  # Enterprise domain entities, interfaces, and RFC 9457 Problem Details
│   ├── repository/              # Data access implementation (sqlc compiled code & integration tests)
│   ├── service/                 # Core domain business logic and transaction management
│   └── transport/
│       └── http/
│           ├── handler/         # HTTP controller handlers & request/response DTOs
│           ├── middleware/      # Auth, CORS, Logger, RequestID, RateLimiter, Recovery, Security
│           └── router.go        # Router configuration and endpoint routing table
├── pkg/
│   ├── hasher/                  # Password hashing (bcrypt with constant-time dummy verification)
│   ├── logger/                  # Structured logging (log/slog)
│   ├── pagination/              # Keyset cursor pagination encoder/decoder
│   ├── response/                # Standardized envelope response helpers
│   └── token/                   # JWT token generator and validator with iss/aud verification
├── docs/
│   ├── adr/                     # Architecture Decision Records
│   └── swagger/                 # OpenAPI 3.0 generated specifications (docs.go, swagger.json)
├── queries/                     # SQL queries compiled by sqlc
├── migrations/                  # Schema migration files
├── bruno/                       # Bruno API Client collection
├── docker-compose.yml           # Local dev orchestrator (PostgreSQL, Adminer, API)
├── Dockerfile                   # Multi-stage container build
├── Makefile                     # Build, test, migration, and tooling targets
├── go.mod
└── go.sum
```

---

## API Documentation & Swagger UI

When running locally in non-production mode (`APP_ENV != "production"`), you can access the interactive Swagger UI at:

👉 **[http://localhost:8080/swagger/index.html](http://localhost:8080/swagger/index.html)**

> [!NOTE]
> In production environments (`APP_ENV=production`), `/swagger/*` is automatically disabled and shielded by Caddy reverse proxy for security. The raw specification is committed at [`docs/swagger/swagger.json`](docs/swagger/swagger.json).

### Key Endpoint Groups:
- **Auth**: `/api/v1/auth/register`, `/api/v1/auth/login`, `/api/v1/auth/refresh`, `/api/v1/auth/logout`
- **Users**: `/api/v1/users/me`
- **Projects**: `/api/v1/projects` (CRUD + `/tasks` nested sub-resource)
- **Tasks**: `/api/v1/tasks` (CRUD, Keyset cursor pagination, Full-Text Search, `/tags` assignment)
- **Tags**: `/api/v1/tags` (CRUD)
- **Health Probes**: `/healthz` (liveness), `/readyz` (readiness)

---

## Getting Started

### Prerequisites
- [Go](https://golang.org/dl/) (version 1.24+)
- [Docker & Docker Compose](https://www.docker.com/)
- Optional: `make`, `swag`, `golangci-lint`

### Environment Configuration

Create a local `.env` file from the example:
```bash
cp .env.example .env
```

| Variable | Default Value | Description |
| :--- | :--- | :--- |
| `IMAGE_TAG` | *(required in prod)* | Application container version tag (e.g. `1.2.2`). Enforced with `${IMAGE_TAG:?}` in `docker-compose.prod.yml` |
| `IMAGE_NAME` | `ghcr.io/nmhiepasd/task-manager-api` | Container registry image repository name |
| `APP_PORT` | `8080` | Server listening port |
| `APP_ENV` | `development` | Environment (`development`, `staging`, `production`) |
| `GIN_MODE` | `debug` | Gin operating mode (`debug`, `release`, `test`) |
| `LOG_LEVEL` | `info` | Structured log level (`debug`, `info`, `warn`, `error`) |
| `JWT_SECRET` | *(required)* | Secret key for signing access tokens (HMAC-SHA256) |
| `JWT_EXPIRATION` | `15m` | Lifetime of access tokens |
| `JWT_REFRESH_EXPIRATION`| `168h` (7 days) | Lifetime of refresh tokens |
| `TRUSTED_PROXIES` | `127.0.0.1,172.28.0.2` | Comma-separated trusted upstream proxy IPs/CIDRs |
| `CORS_ALLOWED_ORIGINS`| `http://localhost:3000,http://localhost:5173` | Comma-separated allowed CORS origins |
| `RATE_LIMIT_AUTH_RATE`| `0.166667` | Allowed requests per second per IP for auth (~10 req/min) |
| `RATE_LIMIT_AUTH_BURST`| `5` | Allowed burst limit for auth |
| `DB_URL` | `postgres://postgres:postgres@localhost:5432/task_manager?sslmode=disable` | PostgreSQL connection string |
| `DB_MAX_CONNS` | `25` | Maximum active DB connections |
| `DB_MIN_CONNS` | `5` | Minimum idle DB connections |
| `DB_MAX_CONN_LIFETIME` | `1h` | Maximum connection reuse duration |
| `DB_MAX_CONN_IDLE_TIME` | `30m` | Maximum connection idle duration |
| `REDIS_URL` | `redis://localhost:6379/0` | Redis connection URL for Asynq queues (`redis-queue` in prod) |
| `REDIS_QUEUE_MAXMEMORY` | `256mb` | `redis-queue` memory limit (`noeviction` + AOF `everysec`) |
| `CACHE_REDIS_URL` | *(defaults to `REDIS_URL`)* | Dedicated Redis URL for cache and rate limiter (`redis-cache` in prod) |
| `CACHE_REDIS_PASSWORD` | *(defaults to `REDIS_PASSWORD` when shared)* | Password for `redis-cache` |
| `REDIS_CACHE_MAXMEMORY` | `128mb` | `redis-cache` memory limit (`allkeys-lru`, no persistence) |
| `ALLOW_SHARED_REDIS` | `false` | Allow `CACHE_REDIS_URL` == `REDIS_URL` in production (not recommended) |
| `WORKER_ENABLED` | `true` | Enable Asynq background worker process |
| `AUTH_LOCKOUT_THRESHOLD` | `5` | Consecutive failed login attempts before temporary lockout (min 3) |
| `AUTH_LOCKOUT_DURATION` | `15m` | Duration an account stays locked after reaching threshold |
| `AUTH_LOCKOUT_WINDOW` | `15m` | Sliding window for counting consecutive failed login attempts |
| `OUTBOX_RELAY_ENABLED` | `true` | Enable Transactional Outbox relay poller |
| `OUTBOX_POLL_INTERVAL` | `1s` | Polling interval for outbox relay worker |
| `OUTBOX_BATCH_SIZE` | `50` | Maximum number of outbox events claimed per batch |
| `OUTBOX_LEASE_SECONDS` | `120` | Lease timeout in seconds before stale `processing` outbox events are reclaimed |
| `REQUEST_TIMEOUT` | `30s` | Maximum HTTP request processing timeout |
| `SERVER_READ_TIMEOUT` | `60s` | HTTP server socket read timeout |
| `SERVER_WRITE_TIMEOUT`| `60s` | HTTP server socket write timeout |
| `S3_ENDPOINT` | `localhost:9000` | S3 / MinIO endpoint for attachments |
| `S3_BUCKET_NAME` | `task-attachments` | Object storage bucket name |
| `MAX_UPLOAD_SIZE_MB` | `10` | Maximum file upload size in MB |
| `ALLOW_LOCAL_WEBHOOKS` | `false` | Allow webhook delivery to loopback and private networks (testing only) |
| `WEBHOOK_MAX_RETRY` | `6` | Maximum retry attempts for failed webhook deliveries |
| `WEBHOOK_ENCRYPTION_KEYS` | *(required in non-test)* | Comma-separated AES-256 key ring (`id1:<key1>,id2:<key2>`) for webhook secret encryption |
| `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID` | *(required with key ring)* | Active key ID in `WEBHOOK_ENCRYPTION_KEYS` used for new encryptions |
| `WEBHOOK_ALLOW_LEGACY_PLAINTEXT` | `false` | Allow delivering webhooks with legacy unencrypted plaintext secrets |
| `WEBHOOK_ENCRYPTION_KEY` | *(legacy fallback)* | Single 32-byte key fallback if `WEBHOOK_ENCRYPTION_KEYS` is not set |
| `BACKUP_CRON` | `0 2 * * *` | Cron schedule for automated Postgres + MinIO backups |
| `BACKUP_RETENTION_COUNT` | `7` | Number of newest DB dumps and MinIO snapshots retained |
| `BACKUP_MAX_AGE_HOURS` | `26` | Max age of `last_success` marker before `backup` container turns unhealthy |
| `BACKUP_RUN_ON_STARTUP` | `true` | Run an initial backup immediately when the `backup` container starts |
| `GRAFANA_ADMIN_USER` | `admin` | Grafana admin username (`docker-compose.monitoring.yml`) |
| `GRAFANA_ADMIN_PASSWORD` | *(required with monitoring)* | Grafana admin password (must be set when running `docker-compose.monitoring.yml`) |
| `GRAFANA_PORT` | `3001` | Localhost-bound port for Grafana (`127.0.0.1:3001`) |

### Quickstart with Docker

To boot the entire stack (PostgreSQL, Adminer, and the Task Manager API) in isolated containers:

```bash
docker compose up --build -d
```
- **API Server & Swagger**: [http://localhost:8080/swagger/index.html](http://localhost:8080/swagger/index.html)
- **Adminer Database UI**: [http://localhost:8081](http://localhost:8081)

### Local Development Setup

1. Start database and UI tooling:
   ```bash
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

4. Regenerate Swagger documentation after handler changes:
   ```bash
   make swagger
   ```

### Container Image Security & Digest Pinning

All container images across `Dockerfile`, [docker-compose.yml](file:///e:/golang/task-manager-api/docker-compose.yml), and [docker-compose.prod.yml](file:///e:/golang/task-manager-api/docker-compose.prod.yml) are pinned to immutable multi-architecture SHA256 digests (`image:tag@sha256:...`) to eliminate floating tags (e.g. `latest`), prevent accidental drift, and protect against upstream supply-chain tampering.

#### Automated Updates
- **Dependabot**: Configured in [.github/dependabot.yml](file:///e:/golang/task-manager-api/.github/dependabot.yml) with weekly schedules for Go dependencies (`gomod`) and GitHub Actions (`github-actions`). Infrastructure container digests are pinned immutably to prevent accidental breaking updates.

#### Manual Digest Lookup & Update
To manually retrieve the canonical multi-platform manifest digest for any image before updating:
```bash
# Query the canonical multi-platform manifest digest
docker buildx imagetools inspect <image>:<tag>

# Examples:
docker buildx imagetools inspect postgres:16-alpine
docker buildx imagetools inspect redis:7-alpine
docker buildx imagetools inspect cgr.dev/chainguard/minio:latest
docker buildx imagetools inspect caddy:2.8-alpine
docker buildx imagetools inspect migrate/migrate:v4.18.2
```
Look for the top-level `Digest: sha256:...` in the output and update the corresponding `image:` declaration.

---

## Observability & Monitoring

The service includes production-grade observability out-of-the-box using **Prometheus**, **OpenTelemetry**, and **Grafana**:

### 1. Prometheus Metrics (`/metrics`)
- **RED Method**: Request rate, error rates, and duration percentiles (`taskmanager_http_requests_total`, `taskmanager_http_request_duration_seconds`).
- **Bounded Cardinality**: Route paths are normalized to Gin route templates (e.g. `/api/v1/tasks/:id`) using `c.FullPath()`.
- **Database Connection Pool Metrics**: Real-time stats on `pgxpool.Pool` (total, idle, acquired, max connections).
- Scrape endpoint available at: **[http://localhost:8080/metrics](http://localhost:8080/metrics)**
- Prometheus UI: **[http://localhost:9090](http://localhost:9090)**

### 2. OpenTelemetry Distributed Tracing
- Tracing provider initialized with standard resource attributes (`service.name=task-manager-api`).
- Standard W3C TraceContext propagation across HTTP boundaries (`traceparent` header).
- Middleware integration via `otelgin`.

### 3. Grafana Dashboards
- Pre-provisioned Prometheus datasource and operational dashboard at: **[http://localhost:3001](http://localhost:3001)** (credentials: `admin` / `admin`).
- Pre-configured panels:
  - **HTTP Request Rate** (Requests/sec by HTTP status)
  - **Latency Percentiles** (p50, p95, p99)
  - **In-Flight Requests**
  - **PostgreSQL Pool Health** (Acquired vs Idle vs Max connections)

### 4. Alertmanager & Alert Rules
- **Declarative Alert Rules (`deploy/prometheus/alerts.yml`)**: Evaluated continuously every 5 seconds by Prometheus:
  - `APIDown` (Critical: instance down for > 30s)
  - `HighHTTPErrorRate` (Critical: 5xx server errors > 5% for 1m)
  - `HighLatencyP95` (Warning: p95 latency > 200ms for 1m)
  - `PostgresPoolNearExhaustion` (Warning: DB connection pool utilization > 80% for 1m)
- **Alertmanager UI**: **[http://localhost:9093](http://localhost:9093)**
- **Grafana Alerting**: Pre-configured Alertmanager datasource viewable at **[http://localhost:3001/alerting](http://localhost:3001/alerting)**

### Production Monitoring Overlay (`docker-compose.monitoring.yml`)

For single-node production deployments, Prometheus and Alertmanager run as an internal overlay sharing `task_network_prod` without publishing ports to the host (Caddy continues blocking public `/metrics`):

```bash
docker compose -f docker-compose.prod.yml -f docker-compose.monitoring.yml up -d
```

Prometheus scrapes `api:8080/metrics` internally (`deploy/prometheus/prometheus.prod.yml`). Grafana is bound strictly to `127.0.0.1:${GRAFANA_PORT:-3001}` (SSH-tunnel access only, anonymous access disabled, `GRAFANA_ADMIN_PASSWORD` required) while Caddy returns `403 Forbidden` for `/grafana/*`. Verify active targets from the host with:

```bash
docker compose -f docker-compose.prod.yml -f docker-compose.monitoring.yml exec prometheus wget -qO- http://localhost:9090/api/v1/targets
```

### Container Log Rotation & Centralized Logging

All services in `docker-compose.prod.yml` share an `x-logging` anchor (`json-file`, `max-size: 10m`, `max-file: 5`, capped at 50 MB per container) to prevent disk exhaustion on single-node hosts. For multi-node or long-term log retention in a later phase, ship Docker `json-file` logs via **Promtail/Alloy → Grafana Loki** or **Filebeat → ELK** without changing application code (the API already emits structured JSON logs to stdout).

### Production Resource Sizing (`docker-compose.prod.yml`)

Each core service enforces `mem_limit` and `cpus` (overridable via `.env`) sized for a small single-node host (2–4 vCPU, 4 GB RAM). Redis `maxmemory` is kept strictly below its container `mem_limit` to leave headroom for AOF/fork overhead:

| Service | `mem_limit` (Env) | `cpus` (Env) | Notes |
| :--- | :--- | :--- | :--- |
| `caddy` | `128m` (`CADDY_MEM_LIMIT`) | `0.50` (`CADDY_CPUS`) | TLS termination & reverse proxy |
| `api` | `512m` (`API_MEM_LIMIT`) | `1.00` (`API_CPUS`) | Go HTTP API + Asynq worker + outbox relay |
| `db` | `1024m` (`DB_MEM_LIMIT`) | `1.00` (`DB_CPUS`) | PostgreSQL 16 primary store |
| `redis-queue` | `384m` (`REDIS_QUEUE_MEM_LIMIT`) | `0.50` (`REDIS_QUEUE_CPUS`) | `REDIS_QUEUE_MAXMEMORY=256mb` (< 384m) |
| `redis-cache` | `192m` (`REDIS_CACHE_MEM_LIMIT`) | `0.25` (`REDIS_CACHE_CPUS`) | `REDIS_CACHE_MAXMEMORY=128mb` (< 192m) |
| `minio` | `512m` (`MINIO_MEM_LIMIT`) | `0.50` (`MINIO_CPUS`) | Object storage for task attachments |

### Network Segmentation (`docker-compose.prod.yml`)

- **`frontend` (`172.28.0.0/16`)**: Connects `caddy` (`172.28.0.2`, matching `TRUSTED_PROXIES`) and `api` (giving `api` outbound internet egress for webhook delivery). Only `caddy` publishes ports `80` and `443` to the host.
- **`backend` (`internal: true`)**: Connects `api`, `caddy` (for MinIO presigned download proxying), `db`, `redis-queue`, `redis-cache`, `minio`, and `backup` with no direct internet egress or host port exposure.

---

## Background Jobs & Task Scheduling (`asynq`)

Asynchronous task processing and recurring jobs are powered by **Asynq** backed by Redis:
- **Priority Queues**:
  - `critical` (weight 6): High-priority alerts and notifications (`task:deadline_reminder`).
  - `default` (weight 3): Recurring scanner tasks (`task:scan_due_tasks`).
  - `low` (weight 1): Periodic database maintenance (`task:cleanup_expired_tokens`).
- **Recurring Jobs**:
  - **Expired Refresh Tokens Pruning**: Scheduled periodically (`CLEANUP_CRON_SCHEDULE`, default `@every 6h`) to clean expired tokens from PostgreSQL.
  - **Upcoming Task Deadline Reminder**: Scheduled periodically (`DEADLINE_REMINDER_CRON_SCHEDULE`, default `@hourly`) to detect tasks approaching deadline within 24 hours and fan out individual alert tasks.
- **Resilience**: Configurable concurrency, automatic exponential backoff retries, and graceful worker draining on SIGTERM/SIGINT.
- **Queue Durability**: Redis runs with `--maxmemory-policy noeviction` (required by Asynq so queued jobs and schedules are never silently evicted under memory pressure) and `--appendonly yes --appendfsync everysec` to survive container restarts.

---

## Task Access & Authorization Policy

The Task Manager REST API implements a strict, centralized access control engine (`internal/authz`) governed by **[ADR-0018: Task Access Policy](docs/adr/0018-task-access-policy.md)**.

### Core Access Principles
1. **Personal vs. Collaborative Scope**:
   - **Personal Tasks** (`project_id == nil`): Accessible exclusively by the task `creator`.
   - **Project-Scoped Tasks** (`project_id != nil`): Membership in the parent project strictly supersedes individual creator/assignee status. If a user is removed from a project, they immediately forfeit all access to its tasks, comments, and attachments—even for tasks they personally created.
2. **Assignee Cleanup**:
   - When a member is removed from a project (`DELETE /api/v1/projects/:id/members/:userId`), all tasks assigned to that member are automatically unassigned (`assignee_id = NULL`) to prevent orphan delegations.
3. **Anti-IDOR Information Masking**:
   - All unauthorized lookup and mutation attempts return **RFC 9457 `404 Not Found`** instead of `403 Forbidden` to prevent malicious tenant enumeration of existing UUIDs.

### Permission Matrix Summary

#### System Roles (`users.role`, [ADR-0021](docs/adr/0021-account-lockout-and-advanced-rbac.md) & [ADR-0023](docs/adr/0023-admin-auditor-scope.md))

> Initial `admin` accounts are provisioned exclusively via CLI (`go run ./cmd/tools/create-admin --email <email>`), never via public registration APIs. Changing a user's role revokes all active refresh tokens, and the last remaining `admin` cannot be demoted (`409 Conflict`).

| System Role | Admin Role/Unlock (`PATCH /admin/users/:id/role`, `POST /admin/users/:id/unlock`) | Audit Logs (`GET /admin/audit/events`) | System Metrics (`GET /system/metrics`) | Webhooks Read (`GET /webhooks*`) | Webhooks Write (`POST/PATCH/DELETE /webhooks*`) | Tasks / Projects / Tags |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **`admin`** | ✅ | ✅ | ✅ | Own / Member | Own / Member | Own / Member *(no cross-user bypass)* |
| **`auditor`** | ❌ `403` | ✅ | ✅ | ✅ *(Read-only)* | ❌ `403` | ❌ `403` |
| **`user`** | ❌ `403` | ❌ `403` | ❌ `403` | Own / Member | Own / Member | Own / Member |

#### Project Roles (`project_members.role`, [ADR-0018](docs/adr/0018-task-access-policy.md))

| Project Role / Actor | View Task / Comments / Files | Create Task / Comments / Upload | Edit Task Details | Delete Task | Moderate / Delete Other's Comments & Files |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **Project Owner** | ✅ | ✅ | ✅ | ✅ | ✅ |
| **Project Editor** | ✅ | ✅ | ✅ | ❌ *(Owner only)* | ❌ *(Own items only)* |
| **Project Viewer** | ✅ | ❌ | ❌ | ❌ | ❌ |
| **Removed Member / Non-Member** | ❌ `404` | ❌ `404` | ❌ `404` | ❌ `404` | ❌ `404` |

For detailed rule specifications, edge cases (e.g. soft-deleted tasks/projects), and test matrices, consult **[`docs/adr/0018-task-access-policy.md`](docs/adr/0018-task-access-policy.md)**.

---

## Event-Driven Webhook System

The API features an asynchronous, enterprise-grade webhook delivery pipeline powered by **Redis** and **Asynq**, detailed in **[`docs/webhooks.md`](docs/webhooks.md)**, **[ADR-0017](docs/adr/0017-webhooks-system-asynq.md)**, and **[ADR-0019](docs/adr/0019-webhook-management-policy.md)**.

### Key Capabilities & Security Controls
- **Event Catalog**:
  - `task.created`, `task.updated`, `task.deleted`, `task.status_changed`, `task.comment_created`, `task.attachment_uploaded`.
- **Anti-SSRF Protection**:
  - Outbound delivery uses a hardened `safehttp.Client` custom dialer with DNS re-resolution before connection. Outbound traffic to private, loopback, link-local, CGNAT, and cloud metadata ranges (RFC 1918, RFC 3927, RFC 6598, AWS IMDS `169.254.169.254`) is blocked at the socket level.
- **Webhook V2 Signature Standard (Anti-Replay)**:
  - Deliveries include `X-Webhook-Id` (stable across retries), `X-Webhook-Timestamp` (fresh per attempt), and `X-Webhook-Signature: v1=<hmac_sha256>`.
  - Signatures are computed over `t.<timestamp>.id.<delivery_id>.<body>` using HMAC-SHA256 with constant-time verification.
- **Write-Only Secret Disclosure**:
  - Webhook secrets are returned **once** upon creation (`POST /api/v1/webhooks`) and masked in all subsequent GET/LIST queries.
  - User-supplied secrets require a minimum of 32 characters; server auto-generates a secure 24-byte crypto-random secret if omitted.
- **Collaborator Lifecycle Synchronization & Role Matrix ([ADR-0019](docs/adr/0019-webhook-management-policy.md))**:
  - Project webhooks are restricted strictly to project owners for management (read, write, delete, ping); non-owners receive RFC 9457 `404 Not Found`.
  - If a member is removed from a project or demoted to `viewer`, all their project-scoped webhooks are automatically deactivated (`is_active = false`) within the same atomic transaction and remain manageable only by project owners.

For signature verification implementations in Go, Node.js, and Python, see **[`docs/webhooks.md`](docs/webhooks.md)**.

---

## Testing Strategy

The repository employs a multi-tiered automated testing regimen:

```bash
# 1. Run unit tests
make test

# 2. Run unit tests with the race detector
make test-race

# 3. Run integration tests with Testcontainers (requires Docker)
make test-integration

# 4. Run fuzz testing on cursor pagination
make test-fuzz

# 5. Run automated OpenAPI contract and property fuzz testing via Schemathesis
make schemathesis

# 6. Generate coverage report
make cover

# 7. Run production smoke tests (isolated rate limit, live webhook delivery verify, MinIO method guard)
bash scripts/smoke-prod.sh http://localhost:8080 <admin_or_auth_token>
# On Windows PowerShell:
pwsh scripts/smoke-prod.ps1 -BaseUrl http://localhost:8080 -Token <admin_or_auth_token>
```

---

## Available Commands (`Makefile`)

| Target | Description |
| :--- | :--- |
| `make run` | Run API server locally with Go |
| `make build` | Compile optimized production binary into `bin/` |
| `make test` | Run fast unit tests (`-short`) |
| `make test-race` | Run unit tests with `-race` detection |
| `make test-integration` | Execute integration tests against real PostgreSQL via Testcontainers |
| `make test-fuzz` | Run property fuzz tests against cursor serialization/deserialization |
| `make bench` | Run microbenchmarks on hot paths (pagination, JWT, Redis cache) |
| `make load-test` | Execute k6 concurrent load testing script |
| `make schemathesis` | Execute property-based API contract and fuzz tests from OpenAPI spec |
| `make cover` | Produce HTML code coverage profile |
| `make lint` | Run `golangci-lint` with strict security and style rules |
| `make swagger` | Generate Swagger OpenAPI specifications via `swaggo/swag` |
| `make migrate-up` | Execute SQL schema migrations up |
| `make migrate-down` | Rollback schema migrations |
| `make sqlc` | Compile type-safe Go repository code from `queries/` |
| `make docker-up` | Start background database and tooling containers |
| `make docker-down` | Stop running containers |

---

## Architecture Decision Records (ADR)

Detailed engineering decision rationale is cataloged in [`docs/adr/`](docs/adr/):
- **[ADR-001: Choosing Gin, sqlc, and pgx](docs/adr/0001-why-gin-sqlc-pgx.md)**
- **[ADR-002: Clean Architecture and RFC 9457 Problem Details](docs/adr/0002-clean-architecture-and-rfc9457.md)**
- **[ADR-003: Security Hardening, Rate Limiting, and CORS](docs/adr/0003-security-hardening-ratelimit-cors.md)**
- **[ADR-004: Keyset Pagination, Full-Text Search, and Anti-IDOR Strategy](docs/adr/0004-keyset-pagination-fts-anti-idor.md)**
- **[ADR-005: Testing Strategy with Testcontainers, Fuzzing, and Goleak](docs/adr/0005-testing-strategy-and-testcontainers.md)**
- **[ADR-006: API Documentation with OpenAPI 3.0 and Swagger UI](docs/adr/0006-api-documentation-and-swagger.md)**
- **[ADR-007: Idempotency-Key Header and Request Timeout Strategy](docs/adr/0007-idempotency-key-and-request-timeout.md)**
- **[ADR-008: Caching Strategy and Performance Optimization](docs/adr/0008-caching-strategy-and-performance-optimization.md)**
- **[ADR-009: CI/CD Pipeline, Security Scanning, and Container Registry Packaging](docs/adr/0009-ci-cd-pipeline-and-container-packaging.md)**
- **[ADR-010: Observability Strategy (Prometheus RED Metrics, OpenTelemetry Tracing, and Grafana)](docs/adr/0010-observability-prometheus-and-opentelemetry.md)**
- **[ADR-011: Background Jobs and Asynchronous Task Processing with Asynq and Redis](docs/adr/0011-background-jobs-with-asynq-and-redis.md)**
- **[ADR-012: Alerting Strategy with Prometheus Alert Rules and Alertmanager](docs/adr/0012-alerting-strategy-with-prometheus-and-alertmanager.md)**
- **[ADR-013: Automated API Contract and Property-Based Fuzz Testing with Schemathesis](docs/adr/0013-automated-api-contract-and-property-fuzz-testing-with-schemathesis.md)**
- **[ADR-014: Project Sharing and Role-Based Access Control (RBAC)](docs/adr/0014-project-sharing-and-collaboration-rbac.md)**
- **[ADR-015: Task Comments Architecture, Access Control, and Moderation](docs/adr/0015-task-comments-architecture-and-moderation.md)**
- **[ADR-016: Task File Attachments with MinIO / S3 Object Storage](docs/adr/0016-file-attachments-minio-s3.md)**
- **[ADR-017: Webhook System with Asynq Background Queue and HMAC-SHA256 Signatures](docs/adr/0017-webhooks-system-asynq.md)**
- **[ADR-018: Task Access Policy and Permission Matrix](docs/adr/0018-task-access-policy.md)**
- **[ADR-019: Webhook Management and Access Policy](docs/adr/0019-webhook-management-policy.md)**
- **[ADR-020: Transactional Outbox Pattern for Reliable Webhook Event Dispatching](docs/adr/0020-transactional-outbox-pattern.md)**
- **[ADR-021: Account Lockout Policy and Advanced Role-Based Access Control (RBAC)](docs/adr/0021-account-lockout-and-advanced-rbac.md)**
- **[ADR-022: Login Response Uniformity and Account Lockout Abuse Mitigation](docs/adr/0022-login-response-and-lockout-abuse.md)**
- **[ADR-023: Admin Auditor Scope](docs/adr/0023-admin-auditor-scope.md)**
- **[ADR-024: Backup and Disaster Recovery Policy](docs/adr/0024-backup-and-recovery-policy.md)** (Runbook: [`docs/runbooks/backup-restore.md`](docs/runbooks/backup-restore.md))
- **[ADR-025: Data Retention and Account Deletion](docs/adr/0025-data-retention-and-account-deletion.md)**
- **Single-Node Production Readiness & Known Limitations**: [`docs/production-readiness.md`](docs/production-readiness.md) *(single-node Compose deployment; no PostgreSQL/Redis/MinIO HA clustering, Kubernetes autoscaling, centralized Loki/ELK, KMS, MFA, or CAPTCHA)*.
- Detailed webhook signature verification instructions and language examples are cataloged in **[`docs/webhooks.md`](docs/webhooks.md)**.
- Detailed performance analysis and benchmark reports are documented in **[`docs/performance.md`](docs/performance.md)**.

---

## License

This project is licensed under the [MIT License](LICENSE).
