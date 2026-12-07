# Release Notes: v1.2.3 — Encrypted Off-Site Backups, Host Monitoring & Supply-Chain Hardening

**Release Date:** December 8, 2026  
**Target Git Tag:** `v1.2.3`  
**Previous Public Release:** `v1.2.2` *(Git tag `v1.2.0` remains deprecated; do not deploy `v1.2.0`)*

---

## Executive Summary

Task Manager API **v1.2.3** closes the remaining single-node production gaps and polishes project documentation for external reviewers:

1. **Client-Side Encrypted Off-Site Backups ([ADR-0024](adr/0024-backup-and-recovery-policy.md)):** `backup` uses a least-privilege read-only PostgreSQL role (`backup_ro`, `000014`) and `age` encryption (`.dump.age`) on `backend` (`internal: true`), while an isolated `offsite-sync` container (`offsite_egress`, `/backups:ro`, zero DB/MinIO credentials) replicates archives via `rclone copy`. Empirically verified on **100k+ seeded tasks** (`2.6M`, `0s` decrypt, `5s` `pg_restore`) and MinIO off-site mirror (`13` objects, `3s` fetch, `0s` mirror, SHA-256 verified) in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md).
2. **Host & Container Observability:** Added `node_exporter` and `cAdvisor` to `docker-compose.monitoring.yml`, 9 host/container alert rules (disk/inode 80%/90%, host RAM, container restart loops, OOM kills), a provisioned Grafana **Host & Containers Overview** dashboard, and verified `warning` + `critical` Alertmanager delivery to Discord ([`docs/runbooks/alerts.md`](runbooks/alerts.md)).
3. **Data Lifecycle & Retention Enforcement ([ADR-0025](adr/0025-data-retention-and-account-deletion.md), [ADR-0026](adr/0026-owned-projects-on-account-deletion.md)):** `DELETE /api/v1/me` now blocks (`409 Conflict`) when owning shared projects and soft-deletes solo owned projects; `task:cleanup_retention_data` enforces 30d/90d retention windows and MinIO object cleanup; storage enqueue failures are logged and metered via `storage_delete_enqueue_failures_total`.
4. **Supply-Chain Security & Fault Injection:** Added keyless **Cosign** image signing, **Syft** SPDX SBOM generation, **SLSA** build provenance attestations, weekly scheduled security scans (`security-scheduled.yml`), and deliberate fault-injection tests (`scripts/chaos-test.sh`, `3/3 PASSED` in [`docs/reliability-tests.md`](reliability-tests.md)).
5. **Documentation & One-Line Demo:** Added [`docs/architecture.md`](architecture.md) (4 Mermaid diagrams), [`docs/engineering-notes.md`](engineering-notes.md), `make demo` (`scripts/demo.sh`), expanded [`bruno/`](../bruno), community health files (`LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`), and a streamlined [`README.md`](../README.md) with embedded screenshots.

---

## What's Changed

### Added
- **Encrypted Off-Site Backups & DR Tooling**: `deploy/postgres/init-backup-role.sh`, migration `000014_create_backup_ro_role`, `age v1.4.0` in `deploy/backup/Dockerfile`, `deploy/offsite-sync/` (`rclone copy`, `rclone.conf.example`, `healthcheck.sh`, `prune-remote.sh`), `scripts/restore-from-offsite.sh`, `scripts/restore-minio-drill.sh`, `scripts/seed-tasks.sh`, and fresh-host DR runbook in [`docs/runbooks/backup-restore.md`](runbooks/backup-restore.md).
- **Host & Container Monitoring**: `node-exporter` and `cadvisor` in `docker-compose.monitoring.yml`, 9 host/container alert rules in `deploy/prometheus/alerts.yml`, and `deploy/grafana/provisioning/dashboards/host-and-containers.json`.
- **Supply-Chain & Scheduled Security**: Keyless Cosign signing, Syft SPDX SBOM, and `actions/attest-build-provenance` in `.github/workflows/ci.yml`; weekly `.github/workflows/security-scheduled.yml`; strict `scripts/check-markdown-links.py` CI gate.
- **Fault-Injection Verification**: `scripts/chaos-test.sh` and [`docs/reliability-tests.md`](reliability-tests.md).
- **Architecture, Demo & Community Files**: [`docs/architecture.md`](architecture.md), [`docs/engineering-notes.md`](engineering-notes.md), [`docs/configuration.md`](configuration.md), [`docs/development.md`](development.md), `make demo` (`scripts/demo.sh`), [`LICENSE`](../LICENSE), [`SECURITY.md`](../SECURITY.md), [`CONTRIBUTING.md`](../CONTRIBUTING.md), GitHub templates, and README screenshots.

### Fixed
- **Owned Projects on Account Deletion ([ADR-0026](adr/0026-owned-projects-on-account-deletion.md))**: Prevented orphaned shared projects by returning `409 Conflict` listing blocking projects while auto-soft-deleting solo owned projects.
- **ADR-0025 Retention Enforcement**: Implemented `task:cleanup_retention_data` (`webhook_deliveries` 30d, `audit_logs` 90d, soft-deleted `tasks`/`projects` 30d + MinIO attachment enqueue).
- **Storage Cleanup Observability**: Replaced ignored `_ =` enqueue errors with contextual logging, `storage_delete_enqueue_failures_total`, and `StorageDeleteEnqueueFailed` alert.
- **Alertmanager & Documentation Accuracy**: Added `slack_critical_webhook_url` fallback routing, removed `inhibit_rules` to avoid empty-`instance` cross-inhibition, and corrected outbox retention documentation (`7-day` window on `@every 6h` cadence) in [`docs/production-readiness.md`](production-readiness.md) and [`CHANGELOG.md`](../CHANGELOG.md).

---

## Verification Evidence

- **Security Scans (Candidate `e258f8d`):** `govulncheck` (`0` vulnerabilities), `gosec` (`0` issues), `Trivy v0.76.2` (`0` High/Critical), `Gitleaks` (`225` commits, `0` leaks) ([`docs/security.md`](security.md#L101-L108)).
- **Extended Smoke Suite (`e258f8d`):** `15/15 PASSED` including `.dump.age` restore, `offsite-sync` metric, and `node-exporter`/`cadvisor` targets ([`docs/smoke-test.md`](smoke-test.md#L82-L87)).
- **Chaos Tests (`1b1e731`):** `3/3 PASSED` (`redis-queue` outage, `SIGKILL api`, bounded `/tmp` disk saturation) ([`docs/reliability-tests.md`](reliability-tests.md)).
- **Off-Site Restore Drills (`e51effb`):** `5s` DB restore on 100k+ seeded tasks (`2.6M` `.dump.age`), `3s` MinIO fetch + `0s` mirror (`13` objects) ([`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md)).
