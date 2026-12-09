# ADR 0024: Backup and Disaster Recovery Policy (Single-Node Production)

## Status
Accepted (Amended by [ADR 0027](./0027-minio-offsite-backup-format.md))

## Context

In a single-node production deployment (`docker-compose.prod.yml`), PostgreSQL (`pgdata_prod`) and MinIO (`miniodata_prod`) hold all durable user, project, task, attachment, webhook, and outbox state. Without automated, verifiable backups, a corrupted migration, accidental deletion, or host disk failure results in permanent data loss.

This ADR defines our **RPO/RTO targets**, **backup scope and cadence**, **out-of-band secret storage requirements**, and **step-by-step disaster recovery procedure**.

---

## Decision

### 1. Recovery Objectives (RPO & RTO)

| Metric | Target | Basis / Notes |
| :--- | :--- | :--- |
| **RPO (Recovery Point Objective)** | **24 hours** (configurable via `BACKUP_CRON`) | Automated daily backup at `02:00 UTC` (`0 2 * * *`), followed by off-site sync at `02:30 UTC` (`30 2 * * *`). |
| **RTO (Recovery Time Objective)** | **Measured: `5s` DB restore (100k+ tasks, `2.6M` `.dump.age`), `3s` MinIO off-site fetch + `< 1s` mirror (13 objects, `17K`)** | Empirically measured via [`restore-from-offsite.sh`](../../scripts/restore-from-offsite.sh) and [`restore-minio-drill.sh`](../../scripts/restore-minio-drill.sh) on commit `e51effb` (`age` decrypt `0s–1s`, off-site DB download `5s` on `320K`), recorded in [`restore-drill-log.md`](../runbooks/restore-drill-log.md). Total end-to-end host recovery scales with off-site download bandwidth and attachment volume size. |

### 2. Backup Scope, Cadence, and Storage Isolation

| Asset | Mechanism | Frequency | Retention | Storage |
| :--- | :--- | :--- | :--- | :--- |
| **PostgreSQL (`task_manager`)** | `pg_dump -Fc` using read-only role `backup_ro` + `age` encryption (`.dump.age`) + `.sha256` (`scripts/backup-db.sh`) | Daily (`BACKUP_CRON`) | `BACKUP_RETENTION_COUNT` (default `7`) | `backups_prod:/backups/postgres` + off-site `rclone copy` |
| **MinIO (`task-attachments`)** | `mc mirror --overwrite` (`scripts/backup-minio.sh`) | Daily, immediately after DB dump | `BACKUP_RETENTION_COUNT` (default `7`) | `backups_prod:/backups/minio` + off-site `rclone copy` |
| **Redis (`redis-queue`)** | AOF (`appendonly yes`, `appendfsync everysec`) | Continuous | Local volume `redisdata_prod` | Not backed up off-site (Postgres `outbox_events` is the durable source of truth for webhooks) |
| **Redis (`redis-cache`)** | None (`allkeys-lru`, `--save ""`) | — | — | Ephemeral cache-aside; rebuilt automatically |

- **Consistency rule:** The PostgreSQL dump and MinIO snapshot are executed back-to-back in `deploy/backup/run-backup.sh` so `task_attachments` rows and S3 objects stay aligned.
- **Volume isolation & least-privilege off-site sync:** `backup` runs on `backend` (`internal: true`, no Internet egress) with read-only DB role `backup_ro` and encrypts dumps with `age` (`BACKUP_AGE_RECIPIENT`) before writing to `backups_prod`. A separate `offsite-sync` container runs on `offsite_egress`, mounts `backups_prod` read-only (`:ro`) with no DB/MinIO credentials, and runs `rclone copy` using a read-only `rclone.conf` secret.
- **Staleness monitoring:** `deploy/backup/healthcheck.sh` marks `backup` `unhealthy` if `/backups/last_success` exceeds `BACKUP_MAX_AGE_HOURS` (`26h`), and `deploy/offsite-sync/healthcheck.sh` marks `offsite-sync` `unhealthy` if `last_offsite_success` exceeds `BACKUP_OFFSITE_MAX_AGE_HOURS` (`28h`). Both export Prometheus metrics (`backup_last_success_timestamp_seconds`, `backup_last_offsite_success_timestamp_seconds`).

### 3. Cryptographic Secrets & Key Escrow (Critical)

> [!CAUTION]
> **Database and MinIO backups do NOT contain application secrets.**
> `WEBHOOK_ENCRYPTION_KEYS` (and legacy `WEBHOOK_ENCRYPTION_KEY`) and `JWT_SECRET` **must be stored separately** in a secure password manager or secrets vault (outside the database backup).

- **Missing `WEBHOOK_ENCRYPTION_KEYS`:** Webhook secrets are encrypted at rest with AES-256-GCM (`enc:v1:<keyID>:...`). If the key ring is lost, restored webhook subscriptions **cannot decrypt their signing secrets**, breaking webhook delivery and requiring every subscriber to rotate/re-register their secret.
- **Missing `JWT_SECRET`:** Restoring without the original `JWT_SECRET` immediately invalidates all active access tokens (users must re-authenticate; refresh tokens stored in PostgreSQL remain valid if DB is intact).
- **Other required recovery secrets:** `DB_PASSWORD`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `REDIS_PASSWORD`, `CACHE_REDIS_PASSWORD`.

### 4. Step-by-Step Disaster Recovery Procedure

Detailed commands are maintained in [`docs/runbooks/backup-restore.md`](../runbooks/backup-restore.md). At a high level:

1. **Provision & restore secrets:** Prepare the target host, clone the repository at the release tag/commit, and restore `.env` from the secure secret vault (including `WEBHOOK_ENCRYPTION_KEYS` and `JWT_SECRET`).
2. **Fetch off-site backups:** Download the latest matching PostgreSQL `.dump` + `.sha256` and MinIO snapshot directory from off-site storage.
3. **Verify integrity:** Run `sha256sum -c <dump>.sha256` before touching any database.
4. **Start data stores only:** `docker compose -f docker-compose.prod.yml up -d db minio`.
5. **Restore PostgreSQL:** Run `scripts/restore-db.sh` (or `pg_restore`), then verify `schema_migrations` (`dirty = false`) and table row counts.
6. **Restore MinIO:** Mirror the matching MinIO snapshot back into `${S3_BUCKET_NAME}` using `mc mirror --overwrite`.
7. **Start application stack & verify:** `docker compose -f docker-compose.prod.yml up -d`, then run `scripts/smoke-prod.sh` (or `scripts/smoke-prod.ps1`) and confirm `/readyz` and webhook encryption checks pass.

---

## Consequences

### Positive
- Clear, empirically measured RPO (`24h`) and RTO (`5s` DB restore for 100k+ tasks, `3s` MinIO off-site fetch + `< 1s` mirror for 13 objects) backed by automated off-site drills.
- Least-privilege separation: `backup` has no Docker socket and no Internet egress (uses `backup_ro` + `age` encryption); `offsite-sync` has no DB/MinIO credentials and mounts `/backups:ro`.
- Explicit operational boundary for cryptographic keys (`age` private identity, `WEBHOOK_ENCRYPTION_KEYS`, `JWT_SECRET`) prevents silent unrecoverable state.

### Negative / Trade-offs
- Off-site recovery requires storing the `age` private identity file (`BACKUP_AGE_IDENTITY_FILE`) outside the production host; losing it renders `.dump.age` backups unrecoverable.
- Point-in-time recovery (PITR via WAL archiving) is out of scope for single-node `v1.2.3`; data between daily backups can be lost up to the RPO window.

---

## References
- [Backup & Restore Runbook](../runbooks/backup-restore.md)
- [PostgreSQL Restore Drill Log](../runbooks/restore-drill-log.md)
- [ADR 0016: File Attachments with MinIO / S3](../adr/0016-file-attachments-minio-s3.md)
- [ADR 0020: Transactional Outbox Pattern](../adr/0020-transactional-outbox-pattern.md)
