# Production-Grade Readiness Checklist

This checklist tracks single-node engineering readiness for **Task Manager API**, following production-grade practices verified via local Docker Compose smoke tests and restore drills. Every completed item links to its verification evidence in this repository.

> **Deployment Scope:** Single-node Docker Compose (`docker-compose.prod.yml` + `docker-compose.monitoring.yml`) verified locally with zero cloud infrastructure cost. See [Known Limitations & Out of Scope by Design](#known-limitations-non-ha) below.

---

## 1. Queue, Cache & Webhook Reliability

- [x] **Separate Redis Queue & Cache**: `redis-queue` enforces `maxmemory-policy noeviction` and `appendonly yes` (AOF), while `redis-cache` uses `allkeys-lru` with AOF disabled; verified by Smoke Test `[12/15]` in [`docs/smoke-test.md`](smoke-test.md).
- [x] **Webhook Delivery & Outbox Retention**: Processed `outbox_events` retain a **7-day** window pruned on a `@every 6h` scheduler cadence (`DeleteOldProcessedOutboxEvents`, [ADR-0025](adr/0025-data-retention-and-account-deletion.md)), paired with atomic `ClaimOutboxEvents` deduplication across 2 API replicas (`--scale api=2`, Smoke Test `[10/15]`) and documented `at-least-once` / `X-Webhook-Id` idempotency in [`docs/webhooks.md`](webhooks.md).

## 2. Backup & Disaster Recovery

- [x] **Backups without Docker socket access (least privilege)**: `backup` container in [`docker-compose.prod.yml`](../docker-compose.prod.yml) runs scheduled PostgreSQL (`pg_dump` via read-only role `backup_ro`) and MinIO backups without mounting `/var/run/docker.sock`, hardened with `read_only: true` and `cap_drop: [ALL]`, exposing `last_success` healthcheck and Prometheus `backup_last_success_timestamp_seconds` ([ADR-0024](adr/0024-backup-and-recovery-policy.md), [`docs/runbooks/backup-restore.md`](runbooks/backup-restore.md)).
- [x] **Off-site encrypted backups**: `backup` encrypts PostgreSQL dumps client-side with `age` (`BACKUP_AGE_RECIPIENT`) on `backend` (`internal: true`, no Internet egress). A separate least-privilege `offsite-sync` container runs on `offsite_egress`, mounts `/backups` read-only (`:ro`) with no DB/MinIO credentials, and ships encrypted `.dump.age` archives + MinIO snapshots via `rclone copy` using a read-only `rclone.conf` secret, exposing `last_offsite_success` healthcheck and `backup_last_offsite_success_timestamp_seconds`.
- [x] **Verified Restore Drills**:
  - Baseline standalone drill: `task_manager_backup_20261129_105721Z.dump` restored in `1s` (`dirty=false`, `0` orphans) on commit `4182767` in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md#L29-L35).
  - Off-site DB drills (`scripts/restore-from-offsite.sh` on commit `e51effb`): `320K` `.dump.age` downloaded in `5s`, decrypted in `1s`, restored in `1s`; `100k+` seeded tasks (`2.6M` `.dump.age`) decrypted in `0s`, restored in `5s` (`dirty=false`, `0` orphans) in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md#L33-L35).
  - Off-site MinIO drill (`scripts/restore-minio-drill.sh` on commit `e51effb`): `task-attachments_backup_20261206_152812Z` (`13` objects, `17K`) downloaded in `3s`, mirrored in `0s`, sample SHA-256 verified in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md#L61-L82).
  - Automated smoke drill (`[14/15]`): verified encrypted `.dump.age` restore & `offsite-sync` metric on `v1.2.3-rc` commit `e258f8d` in [`docs/smoke-test.md`](smoke-test.md#L82-L87).

## 3. Observability & Alerting

- [x] **Production Monitoring Overlay**: [`docker-compose.monitoring.yml`](../docker-compose.monitoring.yml) runs Prometheus (`deploy/prometheus/prometheus.prod.yml`), Alertmanager (`deploy/alertmanager/alertmanager.yml`), Grafana, `postgres-exporter`, `redis-exporter`, `node-exporter`, and `cadvisor` on internal networks, with provisioned `Host & Containers Overview` dashboard (`deploy/grafana/provisioning/dashboards/host-and-containers.json`).
- [x] **Prometheus Targets & Alert Evaluation**: Smoke Test `[15/15]` verified `task-manager-api`, `node-exporter`, and `cadvisor` targets `UP`, host/container alert rules loaded (`task_manager_host_and_container_alerts`), and `APIDown` entering `pending` when `api` is stopped on commit `e258f8d` ([`docs/smoke-test.md`](smoke-test.md#L82-L87)).
- [x] **Live Alert Delivery Confirmation**: Verified `APIDown` (`critical`) and simulated `warning` + `critical` host alerts (`TestHostDiskWarning`, `TestHostDiskCritical`) routed via Alertmanager to Discord (`/slack`) with distinct severity formatting in [`docs/runbooks/alerts.md`](runbooks/alerts.md#L160-L176).

## 4. Container Hardening, Resources & Network Isolation

- [x] **Resource Limits, Log Rotation & Read-Only Rootfs**: [`docker-compose.prod.yml`](../docker-compose.prod.yml) enforces `mem_limit`/`cpus`, `x-logging` (`10m` x `5` files), `cap_drop: [ALL]`, `no-new-privileges:true`, and `read_only: true` on `api`, `backup`, and `offsite-sync` (verified by Smoke Test `[13/15]` and cold-start hardening checks).
- [x] **Network Segmentation**: Only Caddy exposes `80`/`443` on `frontend`; `db`, `redis-queue`, `redis-cache`, `minio`, and `backup` reside on `backend` (`internal: true`); `offsite-sync` is isolated on `offsite_egress` with read-only `/backups` access.

## 5. Security, RBAC & Data Retention

- [x] **RBAC & Admin Unlock**: Role demotion revokes refresh tokens and invalidates cache immediately; Smoke Test `[8/15]` automatically bootstraps an admin via `/app/create-admin` and verifies lockout (`401`) + unlock (`200`) + relogin (`200`) ([`docs/smoke-test.md`](smoke-test.md#L82-L87)).
- [x] **Account Deletion, Owned Projects & Data Retention ([ADR-0025](adr/0025-data-retention-and-account-deletion.md), [ADR-0026](adr/0026-owned-projects-on-account-deletion.md))**: `DELETE /api/v1/me` blocks (`409`) when owning shared projects, soft-deletes solo owned projects, and anonymizes PII; `task:cleanup_retention_data` prunes `webhook_deliveries` (30d), `audit_logs` (90d), and hard-purges expired soft-deleted `tasks`/`projects` (30d) while enqueuing MinIO deletion; storage enqueue failures are logged and metered via `storage_delete_enqueue_failures_total`.
- [x] **Security Scans (Candidate Commit `56899f6`)**: `govulncheck v1.10.0` (`0` vulnerabilities), `gosec` via `golangci-lint v2.15.0` (`0` issues), `Gitleaks v8.24.0` (`257` commits, `0` leaks), and `Trivy v0.76.2` on `local-image:1.2.4-rc` / `alpine:3.21.10` (`0` Critical/High vulnerabilities) recorded in [`docs/security.md`](security.md#L103-L112).

## 6. Performance & End-to-End Verification

- [x] **k6 Load Test (Candidate Commit `34441b5`)**: `p95 = 14.28ms` (threshold `< 200ms`), `p99 = 17.12ms` (`< 500ms`), `98.87 req/s`, `0.00%` errors, `7,093/7,093` checks passed on local Docker Compose (`11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz`, k6 sharing host CPU with the API container) in [`docs/performance.md`](performance.md).
- [x] **Extended Smoke Suite (Candidate Commit `56899f6`)**: `15/15 PASSED` with strict `/app/create-admin` lockout unlock verification, paired with `v1.2.4` encrypted DB (migration `15`, `2.6M`, `5s`) and `local MinIO remote` (`.tar.gz.age`) restore drills in [`docs/smoke-test.md`](smoke-test.md#L82-L90) and [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md).

## 7. Release & Registry Gates (Operator Actions)

- [x] **Deprecate GitHub Release `v1.2.0`**: Marked GitHub Release `v1.2.0` as pre-release/deprecated without moving or deleting git tags.
- [x] **Tag `v1.2.3`, Verify GHCR Image & Publish Release**: Released `v1.2.3` (see [`CHANGELOG.md`](../CHANGELOG.md)).

---

## Known Limitations (Non-HA)

This architecture follows production-grade practices for **single-node Docker Compose deployments**, verified through local smoke tests and restore drills. The following capabilities are intentionally limited or excluded:

- No PostgreSQL replication or automatic failover (single-node Postgres).
- No Redis Sentinel or Cluster (single-node `redis-queue` and `redis-cache`).
- No distributed MinIO cluster (single-node MinIO).
- No centralized log aggregation (Loki/ELK) or full distributed tracing backend; logs use Docker `json-file` with local rotation.
- No external KMS integration for encryption keys, MFA, or CAPTCHA.
- Off-site backup durability depends on the operator-configured `rclone.conf` remote (with bucket versioning/Object Lock) and off-host safekeeping of the `age` private identity key (`BACKUP_AGE_IDENTITY_FILE`).

### Out of Scope by Design

Aligned with a zero-infrastructure-cost, single-node portfolio design, the following are deliberately omitted:

- **Kubernetes / Multi-Node HA:** Single-node Docker Compose avoids cluster orchestration overhead, distributed consensus complexity, and multi-host cloud costs while keeping operations deterministic.
- **Multi-Region Disaster Recovery:** Active-active or cross-region failover is excluded; recovery relies on client-side encrypted off-site backups (`age` + `rclone`) and verified local restore drills.
- **Third-Party Compliance Audits & External Pentesting:** Security assurance relies on automated CI/local scanning (`govulncheck`, `gosec`, `Trivy`, `Gitleaks`), integration tests, and smoke suites rather than paid external penetration tests or formal compliance certifications (SOC 2 / ISO 27001).
