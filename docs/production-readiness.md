# Production Readiness Checklist (`v1.2.2`)

This checklist tracks single-node production readiness for **Task Manager API `v1.2.2`** against [`docs/improvement-plan-v1.2.2.md`](improvement-plan-v1.2.2.md). Every completed item links to its verification evidence in this repository.

> **Deployment Scope:** Single-node Docker Compose (`docker-compose.prod.yml` + `docker-compose.monitoring.yml`). See [Known Limitations (Non-HA)](#known-limitations-non-ha) below before deploying.

---

## 1. Queue, Cache & Webhook Reliability

- [x] **Separate Redis Queue & Cache**: `redis-queue` enforces `maxmemory-policy noeviction` and `appendonly yes` (AOF), while `redis-cache` uses `allkeys-lru` with AOF disabled; verified by Smoke Test `[12/15]` in [`docs/smoke-test.md`](smoke-test.md#L78-L120).
- [x] **Webhook Retention & Delivery Semantics**: Outbox retention reduced to `6h` with atomic `ClaimOutboxEvents` deduplication across 2 API replicas (`--scale api=2`, Smoke Test `[10/15]`) and documented `at-least-once` / `X-Webhook-Id` idempotency in [`docs/webhooks.md`](webhooks.md).

## 2. Backup & Disaster Recovery

- [x] **Automated Off-Socket Backups**: `backup` container in [`docker-compose.prod.yml`](../docker-compose.prod.yml) runs scheduled PostgreSQL (`pg_dump` + `.sha256`) and MinIO backups without mounting `/var/run/docker.sock`, exposing `last_success` healthcheck and Prometheus `backup_last_success_timestamp_seconds` ([ADR-0024](adr/0024-backup-and-recovery-policy.md), [`docs/runbooks/backup-restore.md`](runbooks/backup-restore.md)).
- [x] **Verified Restore Drills**:
  - Standalone drill: `task_manager_backup_20261129_105721Z.dump` restored in `1s` (`dirty=false`, `0` orphans) on commit `4182767` in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md#L29-L33).
  - Automated smoke drill (`[14/15]`): `task_manager_backup_20261204_034158Z.dump` restored & verified on commit `38e09e4` in [`docs/smoke-test.md`](smoke-test.md#L78-L120).

## 3. Observability & Alerting

- [x] **Production Monitoring Overlay**: [`docker-compose.monitoring.yml`](../docker-compose.monitoring.yml) runs Prometheus (`deploy/prometheus/prometheus.prod.yml`), Alertmanager (`deploy/alertmanager/alertmanager.yml`), Grafana, `postgres-exporter`, and `redis-exporter` on internal networks.
- [x] **Prometheus Target & Alert Evaluation**: Smoke Test `[15/15]` verified `task-manager-api` target `UP` and `APIDown` entering `pending` when `api` is stopped on commit `38e09e4` ([`docs/smoke-test.md`](smoke-test.md#L78-L120)).
- [ ] **Live Alert Delivery Confirmation (Operator Gate — X5)**: Operator confirms a real test `APIDown` notification arrived on Slack/Discord/Telegram and records it in [`docs/runbooks/alerts.md`](runbooks/alerts.md#L97-L112).

## 4. Container Hardening, Resources & Network Isolation

- [x] **Resource Limits, Log Rotation & Read-Only Rootfs**: [`docker-compose.prod.yml`](../docker-compose.prod.yml) enforces `mem_limit`/`cpus`, `x-logging` (`10m` x `5` files), `cap_drop: [ALL]`, `no-new-privileges:true`, and `read_only: true` on `api` (verified by Smoke Test `[13/15]` in [`docs/smoke-test.md`](smoke-test.md#L78-L120)).
- [x] **Frontend / Backend Network Segmentation**: Only Caddy exposes `80`/`443` on `frontend`; `db`, `redis-queue`, `redis-cache`, `minio`, and `backup` reside on `backend` (`internal: true`).

## 5. Security, RBAC & Data Retention

- [x] **RBAC & Admin Unlock**: Role demotion revokes refresh tokens and invalidates cache immediately; Smoke Test `[8/15]` automatically bootstraps an admin via `/app/create-admin` and verifies lockout (`401`) + unlock (`200`) + relogin (`200`) ([`docs/smoke-test.md`](smoke-test.md#L78-L120)).
- [x] **Self-Service Account Deletion & Data Export ([ADR-0025](adr/0025-data-retention-and-account-deletion.md))**: `DELETE /api/v1/me` and rate-limited `GET /api/v1/me/export` implemented with integration tests (`TestAccountDeletion_And_Export`).
- [x] **Security Scans (Candidate Commit `8642e7d`)**: `govulncheck v1.9.0` (`0` vulnerabilities), `gosec` (`0` real vulnerabilities, 8 triaged false positives), `Gitleaks v8.30.1` (`208` commits, `0` leaks), and `Trivy v0.76.2` on `local-image:1.2.2-rc` (`0` Critical/High vulnerabilities) recorded in [`docs/security.md`](security.md#L96-L105).

## 6. Performance & End-to-End Verification

- [x] **k6 Load Test (Candidate Commit `34441b5`)**: `p95 = 14.28ms` (threshold `< 200ms`), `p99 = 17.12ms` (`< 500ms`), `98.87 req/s`, `0.00%` errors, `7,093/7,093` checks passed in [`docs/performance.md`](performance.md).
- [x] **Extended Smoke Suite (Candidate Commit `38e09e4`)**: `15/15 PASSED` with zero skipped steps in [`docs/smoke-test.md`](smoke-test.md#L78-L120).

## 7. Release & Registry Gates (Operator Actions)

- [ ] **Deprecate GitHub Release `v1.2.0` (Z1)**: Mark GitHub Release `v1.2.0` as deprecated/pre-release (matching [`docs/RELEASE_NOTES_v1.2.0.md`](RELEASE_NOTES_v1.2.0.md) and [`CHANGELOG.md`](../CHANGELOG.md)) without moving or deleting git tags.
- [ ] **Tag `v1.2.2`, Verify GHCR Image & Publish Release (K4)**: After CI is green on `main`, push tag `v1.2.2`, verify `docker pull ghcr.io/nmhiepasd/task-manager-api:1.2.2`, and publish the GitHub Release from [`docs/RELEASE_NOTES_v1.2.2.md`](RELEASE_NOTES_v1.2.2.md).

---

## Known Limitations (Non-HA)

This architecture is hardened for **single-node production deployments** only. The following capabilities are intentionally out of scope for `v1.2.2`:

- No PostgreSQL replication or automatic failover (single-node Postgres).
- No Redis Sentinel or Cluster (single-node `redis-queue` and `redis-cache`).
- No distributed MinIO cluster (single-node MinIO).
- No Kubernetes manifests or horizontal autoscaling across hosts.
- No centralized log aggregation (Loki/ELK) or full distributed tracing backend; logs use Docker `json-file` with local rotation.
- No external KMS integration for encryption keys, MFA, or CAPTCHA.
- No automated client-side encrypted off-site backup shipping.
