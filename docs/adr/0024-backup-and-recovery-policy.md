# ADR 0024: Backup and Disaster Recovery Policy (Single-Node Production)

## Status
Accepted

## Context

In a single-node production deployment (`docker-compose.prod.yml`), PostgreSQL (`pgdata_prod`) and MinIO (`miniodata_prod`) hold all durable user, project, task, attachment, webhook, and outbox state. Without automated, verifiable backups, a corrupted migration, accidental deletion, or host disk failure results in permanent data loss.

This ADR defines our **RPO/RTO targets**, **backup scope and cadence**, **out-of-band secret storage requirements**, and **step-by-step disaster recovery procedure**.

---

## Decision

### 1. Recovery Objectives (RPO & RTO)

| Metric | Target | Basis / Notes |
| :--- | :--- | :--- |
| **RPO (Recovery Point Objective)** | **24 hours** (configurable via `BACKUP_CRON`) | Automated daily backup at `02:00 UTC` (`0 2 * * *`). Can be tightened (e.g., `0 */6 * * *`) if write volume warrants it. |
| **RTO (Recovery Time Objective)** | **<= 15 minutes** for small-to-medium datasets | Empirically verified at `1s` `pg_restore` (`6s` total drill) on a baseline dump in [`restore-drill-log.md`](../runbooks/restore-drill-log.md); full host recovery depends on off-site download bandwidth and attachment volume size. |

### 2. Backup Scope, Cadence, and Storage Isolation

| Asset | Mechanism | Frequency | Retention | Storage |
| :--- | :--- | :--- | :--- | :--- |
| **PostgreSQL (`task_manager`)** | `pg_dump -Fc` + `.sha256` checksum (`scripts/backup-db.sh`) | Daily (`BACKUP_CRON`) | `BACKUP_RETENTION_COUNT` (default `7`) | `backups_prod:/backups/postgres` |
| **MinIO (`task-attachments`)** | `mc mirror --overwrite` (`scripts/backup-minio.sh`) | Daily, immediately after DB dump | `BACKUP_RETENTION_COUNT` (default `7`) | `backups_prod:/backups/minio` |
| **Redis (`redis-queue`)** | AOF (`appendonly yes`, `appendfsync everysec`) | Continuous | Local volume `redisdata_prod` | Not backed up off-site (Postgres `outbox_events` is the durable source of truth for webhooks) |
| **Redis (`redis-cache`)** | None (`allkeys-lru`, `--save ""`) | — | — | Ephemeral cache-aside; rebuilt automatically |

- **Consistency rule:** The PostgreSQL dump and MinIO snapshot are executed back-to-back in `deploy/backup/run-backup.sh` so `task_attachments` rows and S3 objects stay aligned.
- **Volume isolation & off-site sync:** Backups are written to `backups_prod`, separate from `pgdata_prod` and `miniodata_prod`. Host-level off-site replication (`rsync` or `rclone`) is required to survive full host/disk loss (see [`backup-restore.md`](../runbooks/backup-restore.md)).
- **Staleness monitoring:** `deploy/backup/healthcheck.sh` marks the `backup` container `unhealthy` if `/backups/last_success` is missing or older than `BACKUP_MAX_AGE_HOURS` (default `26` hours).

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
- Clear, measurable RPO (`24h`) and RTO (`<= 15m` baseline) backed by automated restore drills.
- Zero Docker socket exposure in automated backup containers (`deploy/backup/`).
- Explicit operational boundary for cryptographic keys prevents silent unrecoverable webhook state.

### Negative / Trade-offs
- Off-site sync (`rsync`/`rclone`) is operated at the host level rather than inside the Compose stack.
- Point-in-time recovery (PITR via WAL archiving) is out of scope for single-node v1.2.2; data between daily backups can be lost up to the RPO window.

---

## References
- [Backup & Restore Runbook](../runbooks/backup-restore.md)
- [PostgreSQL Restore Drill Log](../runbooks/restore-drill-log.md)
- [ADR 0016: File Attachments with MinIO / S3](../adr/0016-file-attachments-minio-s3.md)
- [ADR 0020: Transactional Outbox Pattern](../adr/0020-transactional-outbox-pattern.md)
