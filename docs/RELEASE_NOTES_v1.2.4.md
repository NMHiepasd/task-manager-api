# Release Notes: v1.2.4 — Backup Correctness, Durable Retention & Documentation Alignment

**Release Date:** December 10, 2026  
**Target Git Tag:** `v1.2.4`  
**Previous Public Release:** `v1.2.3` *(Git tag `v1.2.0` remains deprecated; do not deploy `v1.2.0`)*

---

## Executive Summary

Task Manager API **v1.2.4** is a reliability, security, and correctness patch release with zero added containers and zero infrastructure cost:

1. **Encrypted MinIO Off-Site Backups & Safe Remote Pruning ([ADR-0027](adr/0027-minio-offsite-backup-format.md)):** `scripts/backup-minio.sh` now packs and client-side encrypts MinIO snapshots into `*.tar.gz.age` + `.sha256`; `deploy/offsite-sync/sync.sh` refuses unencrypted MinIO artifacts; `deploy/offsite-sync/prune-remote.sh` prunes by snapshot filename UTC timestamp instead of object `modtime`; `scripts/restore-minio-drill.sh` verifies, decrypts, and restores `.tar.gz.age` archives (verified on `local MinIO remote`).
2. **Least-Privilege Backup Isolation:** `backup` now uses dedicated read-only MinIO credentials (`BACKUP_S3_ACCESS_KEY=backup_s3_ro` / `BACKUP_S3_SECRET_KEY`), metrics volumes are split (`backup_metrics_prod` vs `offsite_metrics_prod`), and `offsite-sync` fails fast on missing/directory `rclone.conf` (`bind.create_host_path: false` + entrypoint check).
3. **Durable Transactional Retention & Batched Purges:** Migration `000015_pending_object_deletions` persists attachment keys in the same transaction as soft-delete purges; a scheduled `@every 5m` worker retries MinIO deletions with exponential backoff, max-attempt exhaustion metrics (`pending_object_deletions_exhausted`), and `PendingObjectDeletionsStuck` alert; retention `DELETE`s execute in configurable batches (`RETENTION_BATCH_SIZE=1000`) with env-driven windows and `retention_purged_rows_total{table}`.
4. **Static Guardrails & Fail-Closed Tests:** Added `TestQueriesSoftDeleteLint` (infers soft-deletable tables from `migrations/*.up.sql` and fixed `ListTasksDueSoon` + `ExportUserComments`), removed the hardcoded bcrypt fallback in `NewAuthService` (fail-fast `(AuthService, error)`), added `TestRouter_AllRoutesFailClosed` covering every registered route, and fixed a concurrent stale-lock deletion race in `Idempotency` middleware.
5. **Documentation Alignment & Privacy Transparency ([ADR-0028](adr/0028-erasure-and-backup-retention.md)):** Aligned security/ERD docs with actual runtime crypto (`bcrypt` cost 12, JWT `HS256`), added explicit `Out of Scope by Design` sections and k6 host hardware specs, documented erasure lifecycle in immutable backups, and added CI validation for `docker-compose.prod.yml`.

---

## Upgrade (from `v1.2.2` / `v1.2.3` to `v1.2.4`)

1. **Provision Read-Only MinIO Credentials for `backup` (Required):**
   - Follow [`docs/runbooks/backup-restore.md`](runbooks/backup-restore.md) to create the `task-attachments-ro` policy and `backup_s3_ro` user in MinIO.
   - Add to `.env`:
     ```env
     BACKUP_S3_ACCESS_KEY=backup_s3_ro
     BACKUP_S3_SECRET_KEY=<strong-read-only-secret>
     ```
2. **Optional Retention Env Vars (defaults match [ADR-0025](adr/0025-data-retention-and-account-deletion.md)):**
   ```env
   RETENTION_WEBHOOK_DELIVERIES_DAYS=30
   RETENTION_SOFT_DELETE_DAYS=30
   RETENTION_AUDIT_LOGS_DAYS=90
   RETENTION_BATCH_SIZE=1000
   ```
3. **Isolated Metrics Volume (`offsite_metrics_prod`):**
   - `docker-compose.prod.yml` introduces `offsite_metrics_prod` for `offsite-sync` (mounted `:ro` at `/var/lib/offsite-metrics` in `backup` and served on `:9106/metrics`); `deploy/prometheus/prometheus.prod.yml` now scrapes `backup:9106/metrics`. Recreate `backup`, `offsite-sync`, and `prometheus` containers on upgrade.
4. **Ensure `rclone.conf` File Exists Before Starting `offsite-sync`:**
   - `docker-compose.prod.yml` uses `bind.create_host_path: false` and `offsite-sync/entrypoint.sh` exits immediately if `deploy/offsite-sync/secrets/rclone.conf` is missing, empty, or a directory.
5. **Apply Migration `000015_pending_object_deletions`:**
   - Runs automatically via the `migration` service in `docker-compose.prod.yml` (`make migrate-up` for local setups).
6. **Clean Up Legacy Unencrypted MinIO Backup Directories (if any):**
   - `scripts/backup-minio.sh` automatically removes legacy unencrypted `task-attachments_backup_*` directories on its next run; `offsite-sync` refuses to sync if any unencrypted MinIO files remain under `/backups/minio`.

---

## Verification Evidence (Candidate Commit `56899f6`, 2026-12-10)

- **Security Scans (`Windows 11` / Docker `29.10.1` / Go `1.27.4`):** `govulncheck v1.10.0` (`0` vulnerabilities), `gosec` via `golangci-lint v2.15.0` (`0` issues), `Trivy v0.76.2` on `local-image:1.2.4-rc` / `alpine:3.21.10` (`0` High/Critical), `Gitleaks v8.24.0` (`257` commits, `3.25 MB`, `0` leaks) ([`docs/security.md`](security.md#L103-L112)).
- **Extended Smoke Suite (`scripts/smoke-prod.ps1`, `2026-12-10 08:43:22Z`):** `15/15 PASSED` including strict `/app/create-admin` lockout unlock, 2-replica outbox dedup, `enc:v1:` secrets, and Prometheus targets + `APIDown` alert ([`docs/smoke-test.md`](smoke-test.md#L82-L90)).
- **PostgreSQL Encrypted Restore Drill (`2026-12-10 08:48:36Z`):** `task_manager_backup_20261210_084723Z.dump.age` (`2.6M`, `101,042` tasks, migration `15`, `dirty=false`, `0` orphans) decrypted in `0s`, restored in `5s` ([`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md)).
- **MinIO Encrypted Local Restore Drill (`local MinIO remote`, `2026-12-10 08:46:07Z`):** `task-attachments_backup_20261210_084559Z.tar.gz.age` (`4.0K` archive / `33K` extracted, `2` objects, `age v1.4.0`, `rclone 1.69.1`) downloaded in `2s`, decrypted in `0s`, mirrored in `1s`, sample SHA-256 match ([`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md)).
