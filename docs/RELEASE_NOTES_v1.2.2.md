# Release Notes: v1.2.2 — Single-Node Production Hardening, Observability & Account Self-Service

**Release Date:** December 4, 2026  
**Target Git Tag:** `v1.2.2`  
**Previous Public Release:** `v1.2.1` *(Git tag `v1.2.0` remains deprecated; do not deploy `v1.2.0`)*

---

## Executive Summary

Task Manager API **v1.2.2** hardens single-node production operations across Redis durability, automated backups, internal monitoring & alerting, container/network isolation, and user data self-service:

1. **Redis Queue Durability & Cache Isolation**: Split Redis into `redis-queue` (`noeviction` + AOF) and `redis-cache` (`allkeys-lru`, AOF disabled), with `Config.Validate` guarding against shared Redis in production unless `ALLOW_SHARED_REDIS=true`.
2. **Automated Off-Socket Backups & Restore Drills ([ADR-0024](adr/0024-backup-and-recovery-policy.md))**: Added scheduled Postgres + MinIO backup service (`backup`) without Docker socket access, `last_success` healthcheck, `backup_last_success_timestamp_seconds` metric, and automated `scripts/restore-drill.sh` verification.
3. **Production Monitoring Overlay & Runbooks**: Added `docker-compose.monitoring.yml` (Prometheus, Alertmanager, Grafana, Postgres/Redis exporters) with 11 alert rules (`deploy/prometheus/alerts.yml`) and triage runbook ([`docs/runbooks/alerts.md`](runbooks/alerts.md)).
4. **Container & Network Hardening**: Added resource limits, `x-logging` rotation, `cap_drop: [ALL]`, `no-new-privileges`, `read_only: true` on `api`, and `frontend` / `backend` (`internal: true`) network segmentation in `docker-compose.prod.yml`.
5. **Account Self-Service & Data Retention ([ADR-0025](adr/0025-data-retention-and-account-deletion.md))**: Added `DELETE /api/v1/me` (password-verified deletion + token/cache revocation) and rate-limited `GET /api/v1/me/export` (JSON bundle of user, projects, tasks, comments, tags).

---

## What's Changed

### Added
- **Backup & Restore Automation**: `deploy/backup/` container (`Dockerfile`, `entrypoint.sh`, `run-backup.sh`, `healthcheck.sh`), `scripts/restore-drill.sh`, [`docs/runbooks/backup-restore.md`](runbooks/backup-restore.md), and [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md).
- **Monitoring Stack**: `docker-compose.monitoring.yml`, `deploy/prometheus/prometheus.prod.yml`, `deploy/prometheus/alerts.yml`, `deploy/alertmanager/alertmanager.yml`, and [`docs/runbooks/alerts.md`](runbooks/alerts.md).
- **GDPR-Style Self-Service ([ADR-0025](adr/0025-data-retention-and-account-deletion.md))**: `DELETE /api/v1/me` and `GET /api/v1/me/export` endpoints with Swagger docs and integration tests (`TestAccountDeletion_And_Export`).
- **15-Step Extended Smoke Suite**: Added Redis policy/AOF (`[12/15]`), read-only API rootfs (`[13/15]`), PostgreSQL restore drill (`[14/15]`), and Prometheus target UP + `APIDown` alert pending (`[15/15]`) checks to `scripts/smoke-prod.sh` and `scripts/smoke-prod.ps1`, plus automated `/app/create-admin` bootstrap in `[8/15]`.
- **Production Readiness Checklist**: [`docs/production-readiness.md`](production-readiness.md) linking every verification artifact and documenting single-node (non-HA) scope.

### Changed
- **Outbox Retention**: Reduced `outbox_events` retention cleanup window from 7 days to `6h` (`OutboxRetentionAge`) and clarified `at-least-once` delivery + `X-Webhook-Id` idempotency in [`docs/webhooks.md`](webhooks.md).
- **Immediate RBAC Demotion Effect**: Updating a user's role revokes refresh tokens and invalidates auth/user caches immediately.
- **Compose Production Defaults**: Removed legacy `IMAGE_TAG:-1.0.0` fallback in `docker-compose.prod.yml` in favor of required `${IMAGE_TAG:?IMAGE_TAG is required}`.

---

## Known Limitations (Single-Node Only)

`v1.2.2` is designed for **single-node production deployments**. High-availability clustering (PostgreSQL replication/failover, Redis Sentinel/Cluster, distributed MinIO), Kubernetes autoscaling, centralized log aggregation (Loki/ELK), KMS, MFA, and CAPTCHA remain out of scope for future releases.

---

## Verification Evidence

- **k6 Load Test (Commit `34441b5`)**: `p95 = 14.28ms`, `p99 = 17.12ms`, `98.87 req/s`, `0.00%` error rate, `7,093/7,093` checks ([`docs/performance.md`](performance.md)).
- **Security Scans (Commit `8642e7d`)**: `govulncheck v1.9.0` (`0` vulns), `gosec` (`0` real vulns), `Gitleaks v8.30.1` (`0` leaks across 208 commits), `Trivy v0.76.2` (`0` Critical/High vulns on `local-image:1.2.2-rc`) ([`docs/security.md`](security.md#L96-L105)).
- **Extended Production Smoke Suite (Commit `38e09e4`)**: `15/15 PASSED` with zero skipped steps ([`docs/smoke-test.md`](smoke-test.md#L78-L120)).
