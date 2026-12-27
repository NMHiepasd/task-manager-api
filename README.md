# Task Manager REST API

[![CI](https://github.com/NMHiepasd/task-manager-api/actions/workflows/ci.yml/badge.svg)](https://github.com/NMHiepasd/task-manager-api/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/NMHiepasd/task-manager-api)](https://github.com/NMHiepasd/task-manager-api/releases)
[![Go Version](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![OpenAPI 3.0](https://img.shields.io/badge/OpenAPI-3.0%20%2F%20Swagger-green.svg)](docs/swagger/swagger.json)

**Single-node Task Manager REST API in Go following production-grade engineering practices**, featuring Clean Architecture, PostgreSQL Transactional Outbox webhooks, AES-256-GCM secret encryption, client-side `age`-encrypted off-site backups, and full-stack Prometheus/Grafana observability.

---

## 30-Second Summary

- **Type-safe SQL & Clean Architecture:** Gin + `pgx/v5` + `sqlc` across Handler → Service (`WithTx`) → Repository, returning strict **RFC 9457** `application/problem+json` errors ([ADR-0001](docs/adr/0001-why-gin-sqlc-pgx.md)).
- **Reliable Event Delivery:** Transactional Outbox (`FOR UPDATE SKIP LOCKED`) + dedicated `redis-queue` (`noeviction` + AOF) + HMAC-SHA256 V2 replay-resistant webhooks with anti-SSRF IP filtering ([ADR-0020](docs/adr/0020-transactional-outbox-pattern.md), [`docs/webhooks.md`](docs/webhooks.md)).
- **Defense-in-Depth Security:** Anti-IDOR (`404` on unauthorized resources), uniform `401` lockout protection, key-ring AES-256-GCM encryption at rest, and `0` High/Critical findings across `govulncheck`, `gosec`, `Trivy`, and `Gitleaks` ([`docs/security.md`](docs/security.md#L113-L124)).
- **Measured Performance:** `p95 = 14.28ms` (`< 200ms` threshold) and `p99 = 17.12ms` at `98.87 req/s` with `0.00%` error rate in local k6 load testing on `11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz` ([`docs/performance.md`](docs/performance.md)).
- **Least-Privilege Off-Site Backups:** `backup` (`backup_ro` + `backup_s3_ro` + `age` encryption, no Docker socket, no Internet) + isolated `offsite-sync` (`rclone copy`, `/backups:ro`), empirically verified at **`5s` DB restore** for 100k+ seeded tasks ([`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md#L35-L36)).
- **Full Single-Node Observability:** Prometheus RED + DB/Redis + `node_exporter` + `cAdvisor` metrics, provisioned Grafana dashboards, and 24 alert rules verified live to Discord/Slack ([`docs/runbooks/alerts.md`](docs/runbooks/alerts.md#L162-L184)).

---

## Quick Start (One-Line Demo)

Requires only **Docker**:

```bash
git clone https://github.com/NMHiepasd/task-manager-api.git
cd task-manager-api
make demo
```

- **Swagger UI:** `http://localhost:8080/swagger/index.html`
- **Grafana:** `http://localhost:3001` (`admin` / `admin`)
- **Adminer DB UI:** `http://localhost:8081`
- **Bruno API Collection:** [`bruno/`](bruno) (register, login, create project, task, webhook)

---

## Screenshots

| Swagger UI (OpenAPI 3.0) | Grafana Service Overview |
| :---: | :---: |
| ![Swagger UI](docs/images/swagger-ui.png) | ![Grafana Dashboard](docs/images/grafana-host-dashboard.png) |

**Live Alertmanager → Discord Notifications (`warning` & `critical`):**

![Discord Alertmanager Notifications](docs/images/alert-discord.png)

For full environment variables, production Compose (`docker-compose.prod.yml` + `docker-compose.monitoring.yml`), and local Go workflow, see [`docs/configuration.md`](docs/configuration.md) and [`docs/development.md`](docs/development.md).

---

## Architecture

Only Caddy is exposed on `frontend`; PostgreSQL, Redis (`redis-queue`, `redis-cache`), MinIO, `backup`, and Prometheus stay on an internal-only `backend` bridge (`internal: true`); `offsite-sync` is isolated on `offsite_egress` with read-only access to encrypted archives.

- **System, Network, Middleware & Outbox Diagrams:** [`docs/architecture.md`](docs/architecture.md)
- **Database Schema (ERD):** [`docs/erd.md`](docs/erd.md)

---

## Key Engineering Decisions (ADRs)

Full decision records (29 ADRs total) live in [`docs/adr/`](docs/adr):

| Area | Decision & Trade-off | Reference |
| :--- | :--- | :--- |
| **Data Access** | `sqlc` + `pgx/v5` over ORMs for compile-time SQL safety and explicit transactions | [ADR-0001](docs/adr/0001-why-gin-sqlc-pgx.md) |
| **Pagination** | Keyset cursor `(created_at, id)` instead of `OFFSET` for constant-time paging | [ADR-0004](docs/adr/0004-keyset-pagination-and-search.md) |
| **Idempotency** | Atomic PostgreSQL `Idempotency-Key` reservation with payload hash & stale-lock takeover | [ADR-0007](docs/adr/0007-idempotency-key-and-request-timeout.md) |
| **Redis Split** | Separate `redis-queue` (`noeviction` + AOF) and `redis-cache` (`allkeys-lru`) | [ADR-0011](docs/adr/0011-background-jobs-with-asynq-and-redis.md) |
| **Webhooks** | Transactional `outbox_events` (`SKIP LOCKED`), AES-256-GCM key ring, anti-SSRF, V2 HMAC | [ADR-0017](docs/adr/0017-webhooks-system-asynq.md), [ADR-0020](docs/adr/0020-transactional-outbox-pattern.md) |
| **Anti-Enumeration** | Uniform `401` across bad password, missing email, and locked accounts | [ADR-0022](docs/adr/0022-login-response-and-lockout-abuse.md) |
| **Backup & DR** | Least-privilege `backup_ro` + `backup_s3_ro`, client-side `age` encryption (`.dump.age`, `.tar.gz.age`), isolated `offsite-sync` | [ADR-0024](docs/adr/0024-backup-and-recovery-policy.md), [ADR-0027](docs/adr/0027-minio-offsite-backup-format.md) |
| **DB Least Privilege** | Runtime `api`/`worker` connect as non-superuser `taskmgr_app` (`DB_URL`); `postgres` owns schema & runs migrations (`MIGRATE_DB_URL`), provisioned via `deploy/postgres/init-roles.sh` / `make db-roles` | [ADR-0029](docs/adr/0029-least-privilege-app-db-role.md) |
| **Data Lifecycle & Privacy** | `DELETE /api/v1/me` anonymizes PII & blocks (`409`) on shared owned projects; `GET /me/export` excludes soft-deleted tasks/projects; erased data expires from immutable backups within `BACKUP_REMOTE_RETENTION_DAYS` (30d) | [ADR-0025](docs/adr/0025-data-retention-and-account-deletion.md), [ADR-0026](docs/adr/0026-owned-projects-on-account-deletion.md), [ADR-0028](docs/adr/0028-erasure-and-backup-retention.md) |

---

## Security & Reliability Evidence

| Check | Result | Evidence |
| :--- | :--- | :--- |
| **govulncheck** | `0` application vulnerabilities (`v1.9.0`, `go1.27.4`) | [`docs/security.md`](docs/security.md#L113-L124) |
| **gosec** | `0` issues (`v2.30.0` / `golangci-lint v2.15.0`) | [`docs/security.md`](docs/security.md#L113-L124) |
| **Trivy** | `0` High/Critical OS or Go binary CVEs (`alpine:3.21.10`) | [`docs/security.md`](docs/security.md#L113-L124) |
| **Gitleaks** | `0` secret leaks across full git history | [`docs/security.md`](docs/security.md#L113-L124) |
| **CodeQL (Go)** | `0` open alerts (`github/codeql-action@v4.39.6`, weekly + PR) | [`docs/security.md`](docs/security.md#L196-L204) |
| **DAST Baseline (ZAP)** | `0` High alerts (`zap-api-scan.py -S` on OpenAPI spec) | [`docs/security.md`](docs/security.md#L206-L212) |
| **Coverage Gates** | `service` `70.4%` (≥65%), `authz` `94.3%` (≥80%), `auth_service` `80.2%`, `outbox_relay` `85.3%` (≥70%) | [`scripts/check-coverage.sh`](scripts/check-coverage.sh) |
| **k6 + pprof (3 runs)** | Median `p95 = 17.47ms` (`±1.04ms`), `97.27 req/s`, CPU `13.9%–15.8%` (local `i5-1135G7 @ 2.40GHz`) | [`docs/performance.md`](docs/performance.md#L301-L343) |
| **Local Smoke Suite** | `15/15 PASSED` (2-replica outbox dedup, `enc:v1:`, admin unlock, Prometheus alerts) | [`docs/smoke-test.md`](docs/smoke-test.md#L82-L89) |

### Verifying Container Image & SBOM

Pull and verify published GHCR images by immutable **digest**:

```bash
IMAGE_DIGEST="ghcr.io/nmhiepasd/task-manager-api@sha256:<digest>"
docker pull "${IMAGE_DIGEST}"

cosign verify \
  --certificate-identity-regexp="https://github.com/NMHiepasd/task-manager-api/.github/workflows/ci.yml@.*" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com" \
  "${IMAGE_DIGEST}"

cosign verify-attestation \
  --type spdxjson \
  --certificate-identity-regexp="https://github.com/NMHiepasd/task-manager-api/.github/workflows/ci.yml@.*" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com" \
  "${IMAGE_DIGEST}"
```

---

## Operations: Backup & Host Monitoring

- **Encrypted Off-Site Backups:** Daily `pg_dump` (via read-only role `backup_ro`) encrypted with `age` + MinIO snapshot, replicated via `rclone copy` (`offsite-sync` on `offsite_egress`).
- **Measured RTO:** Off-site drill on **100k+ seeded tasks** (`2.6M` `.dump.age`) decrypted in `0s` and restored in `5s`; MinIO off-site drill (`13` objects) fetched in `3s` and mirrored in `0s` with SHA-256 match ([`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md)).
- **One-Step Off-Site Drills:** [`scripts/restore-from-offsite.sh`](scripts/restore-from-offsite.sh) and [`scripts/restore-minio-drill.sh`](scripts/restore-minio-drill.sh); full fresh-host DR procedure in [`docs/runbooks/backup-restore.md`](docs/runbooks/backup-restore.md).
- **Host & Container Monitoring:** `node_exporter` + `cAdvisor` + 24 alert rules (disk/inode 80%/90%, host RAM, container restart loops, OOM kills, backup staleness, stuck MinIO deletions) + provisioned Grafana dashboards ([`docs/runbooks/alerts.md`](docs/runbooks/alerts.md)).

---

## Testing

| Tier | Command | Purpose |
| :--- | :--- | :--- |
| **Unit + Race** | `go test -race -short ./...` | Fast isolated unit & concurrency checks |
| **Integration** | `make test-integration` | Real PostgreSQL 16 via Testcontainers (`-tags=integration`) |
| **Fuzzing** | `make test-fuzz` | Cursor pagination binary decoding robustness |
| **Contract Fuzz** | `make schemathesis` | OpenAPI 3.0 property-based fuzz testing |
| **Load & Smoke** | `make load-test` / `scripts/smoke-prod.sh` | k6 throughput/latency & 15-step end-to-end local Docker Compose smoke suite |

---

## Known Limitations & Out of Scope by Design

This system follows production-grade single-node engineering practices and is verified via local Docker Compose smoke tests and restore drills ([`docs/production-readiness.md`](docs/production-readiness.md#L54-L71)):

- No PostgreSQL replication / automatic failover, Redis Sentinel/Cluster, or distributed MinIO.
- No centralized log aggregation (Loki/ELK) or external KMS/MFA/CAPTCHA; logs use Docker `json-file` rotation.
- Off-site durability relies on operator-configured remote bucket versioning/Object Lock and off-host storage of the `age` private key (`BACKUP_AGE_IDENTITY_FILE`).

### Out of Scope by Design

Consistent with a zero-infrastructure-cost, single-node portfolio architecture, the following are intentionally excluded:

- **Kubernetes / Multi-Node HA:** Single-node Docker Compose avoids cluster orchestration overhead, distributed consensus complexity, and multi-host cloud costs while keeping operations deterministic.
- **Multi-Region Disaster Recovery:** Active-active or cross-region replication is omitted; durability relies on encrypted off-site backups (`age` + `rclone`) and verified local restore drills.
- **Third-Party Compliance Audits & External Pentesting:** Security is verified through automated static/container/secret scanning (`govulncheck`, `gosec`, `Trivy`, `Gitleaks`), integration tests, and smoke checks rather than paid external audits or formal compliance certifications (SOC 2 / ISO 27001).

---

## Documentation Index

- **Architecture & Schema:** [`docs/architecture.md`](docs/architecture.md) · [`docs/erd.md`](docs/erd.md) · [`docs/engineering-notes.md`](docs/engineering-notes.md) · [`docs/adr/`](docs/adr)
- **Setup & Config:** [`docs/configuration.md`](docs/configuration.md) · [`docs/development.md`](docs/development.md) · [`CONTRIBUTING.md`](CONTRIBUTING.md)
- **Operations & Runbooks:** [`docs/production-readiness.md`](docs/production-readiness.md) · [`docs/runbooks/backup-restore.md`](docs/runbooks/backup-restore.md) · [`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md) · [`docs/runbooks/alerts.md`](docs/runbooks/alerts.md)
- **Security & Verification:** [`SECURITY.md`](SECURITY.md) · [`docs/security.md`](docs/security.md) · [`docs/repo-settings.md`](docs/repo-settings.md) · [`docs/performance.md`](docs/performance.md) · [`docs/smoke-test.md`](docs/smoke-test.md) · [`docs/reliability-tests.md`](docs/reliability-tests.md) · [`docs/webhooks.md`](docs/webhooks.md)
- **Releases:** [`CHANGELOG.md`](CHANGELOG.md) · [`LICENSE`](LICENSE)
