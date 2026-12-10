# System Architecture

This document illustrates the runtime architecture, network isolation, request lifecycle, and asynchronous webhook delivery pipeline of **Task Manager REST API** for single-node Docker Compose deployments using production-grade engineering practices.

For the relational database schema, see **[`docs/erd.md`](erd.md)**.

---

## 1. System Context

Clients interact exclusively over HTTPS through Caddy, while the Go API coordinates transactional persistence in PostgreSQL, cache-aside reads in Redis, object storage in MinIO, and asynchronous jobs via Asynq.

```mermaid
flowchart LR
    Client["API Clients / Swagger UI"] -->|"HTTPS (443)"| Caddy["Caddy Reverse Proxy"]
    Caddy -->|"HTTP (8080)"| API["Task Manager API (Go / Gin + Asynq)"]
    API -->|"pgx/v5 + sqlc"| PG["PostgreSQL 16 (Primary Data + Outbox)"]
    API -->|"Asynq (AOF, noeviction)"| RQ["Redis Queue"]
    API -->|"Cache-Aside (allkeys-lru)"| RC["Redis Cache"]
    API -->|"S3 API + Presigned URLs"| MinIO["MinIO Object Storage"]
    API -->|"HMAC-SHA256 V2 (Anti-SSRF)"| Webhook["External Webhook Receivers"]
    Backup["Backup & Offsite-Sync"] -->|"Encrypted (.dump.age) + rclone copy"| Remote["Off-Site Object Storage (R2 / S3 / B2)"]
    Prom["Prometheus + Alertmanager + Grafana"] -->|"Metrics & Alerts"| Discord["Slack / Discord Operator Alerts"]
```

**Related ADRs:** [ADR-0001](adr/0001-why-gin-sqlc-pgx.md), [ADR-0008](adr/0008-caching-strategy-and-performance-optimization.md), [ADR-0010](adr/0010-observability-prometheus-and-opentelemetry.md), [ADR-0016](adr/0016-file-attachments-minio-s3.md).

---

## 2. Container & Network Topology

Docker Compose enforces strict network segmentation: only Caddy is exposed to external traffic on `frontend`, stateful datastores and `backup` stay on an internal-only `backend` bridge, and `offsite-sync` runs on a separate `offsite_egress` network with read-only `/backups` access and zero database credentials.

```mermaid
flowchart TB
    subgraph FE["frontend network (Public Ingress)"]
        Caddy["caddy (80 / 443)"]
        AM["alertmanager (9093)"]
        Grafana["grafana (127.0.0.1:3001)"]
    end

    subgraph BE["backend network (internal: true, No Internet)"]
        API["api (read_only, cap_drop ALL)"]
        DB["db (postgres:16-alpine)"]
        RQ["redis-queue (AOF, noeviction)"]
        RC["redis-cache (allkeys-lru)"]
        MinIO["minio"]
        Backup["backup (backup_ro + age, read_only)"]
        Prom["prometheus + exporters (node_exporter, cadvisor)"]
    end

    subgraph EG["offsite_egress network (Internet Egress Only)"]
        Offsite["offsite-sync (rclone copy, read_only)"]
    end

    Caddy --> API
    API --> DB
    API --> RQ
    API --> RC
    API --> MinIO
    Backup -->|"pg_dump (backup_ro) + mc mirror"| DB
    Backup --> MinIO
    Backup -.->|"backups_prod (rw/ro) + isolated metrics volumes"| Offsite
    Prom --> API
    Prom --> Backup
    Prom --> AM
    Grafana --> Prom
```

**Related ADRs:** [ADR-0009](adr/0009-ci-cd-pipeline-and-container-packaging.md), [ADR-0012](adr/0012-alerting-strategy-with-prometheus-and-alertmanager.md), [ADR-0024](adr/0024-backup-and-recovery-policy.md).

---

## 3. Request Lifecycle & Middleware Chain

Every HTTP request traverses a deterministic global middleware pipeline before reaching route-level authentication, RBAC, and idempotency guards, returning standardized RFC 9457 `application/problem+json` errors on failure.

```mermaid
flowchart LR
    Req["Incoming HTTP Request"] --> OTEL["1. OpenTelemetry (otelgin)"]
    OTEL --> ReqID["2. RequestID"]
    ReqID --> Log["3. StructuredLogger (slog)"]
    Log --> Rec["4. Recovery"]
    Rec --> Sec["5. SecurityHeaders & CORS"]
    Sec --> TO["6. Request Timeout"]
    TO --> Gzip["7. Gzip & ETag"]
    Gzip --> Err["8. ErrorHandler (RFC 9457)"]
    Err --> Size["9. RequestSizeLimiter"]
    Size --> Prom["10. Prometheus RED Metrics"]
    Prom --> Guard["Route Guards (RateLimit / JWT / RBAC / Idempotency)"]
    Guard --> Handler["Handler -> Service (WithTx) -> sqlc"]
```

**Related ADRs:** [ADR-0002](adr/0002-disable-trailing-slash-redirects.md), [ADR-0003](adr/0003-rate-limiting-and-security-headers.md), [ADR-0007](adr/0007-idempotency-key-and-request-timeout.md), [ADR-0023](adr/0023-admin-auditor-scope.md).

---

## 4. Transactional Outbox to Webhook Delivery

Domain mutations write business state and an `outbox_events` row inside the same PostgreSQL ACID transaction, eliminating dual-write anomalies; background workers claim batches with `FOR UPDATE SKIP LOCKED`, decrypt signing secrets, and enforce anti-SSRF checks before dispatching.

```mermaid
sequenceDiagram
    participant C as Client
    participant A as API Service
    participant DB as PostgreSQL (WithTx)
    participant R as Outbox Relay (1s poll)
    participant Q as Redis Queue (Asynq)
    participant W as Webhook Worker
    participant T as Target Endpoint

    C->>A: POST /api/v1/tasks
    A->>DB: BEGIN -> INSERT tasks + INSERT outbox_events -> COMMIT
    A-->>C: 201 Created
    loop Every 1s
        R->>DB: ClaimOutboxEvents (FOR UPDATE SKIP LOCKED)
        R->>Q: Enqueue TypeSendWebhook
        R->>DB: MarkOutboxEventsPublished
    end
    Q->>W: ProcessSendWebhook
    W->>W: Decrypt enc:v1 secret & Validate Anti-SSRF IP
    W->>T: POST payload (X-Webhook-Id, X-Webhook-Timestamp, v1=HMAC)
    T-->>W: 2xx / Error (retry with backoff)
    W->>DB: INSERT webhook_deliveries
```

**Related ADRs:** [ADR-0011](adr/0011-background-jobs-with-asynq-and-redis.md), [ADR-0017](adr/0017-webhooks-system-asynq.md), [ADR-0020](adr/0020-transactional-outbox-pattern.md).

---

## 5. Database Schema (ERD)

The relational data model (users, projects, project members, tasks, comments, attachments, tags, webhooks, outbox events, idempotency keys, and audit logs) is documented in **[`docs/erd.md`](erd.md)**.
