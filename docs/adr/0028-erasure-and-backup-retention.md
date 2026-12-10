# ADR 0028: Right to Erasure (`DELETE /me`), Backup Retention, and Export Scope

## Status
Accepted (amends [ADR 0025](./0025-data-retention-and-account-deletion.md))

## Context

Under [ADR 0025](./0025-data-retention-and-account-deletion.md) and [ADR 0026](./0026-owned-projects-on-account-deletion.md), `DELETE /api/v1/me` immediately anonymizes the caller's `users` row (`email -> deleted+<user_id>@deleted.invalid`, `full_name -> "Deleted User"`, unusable `password_hash`, `deleted_at = NOW()`), revokes all `refresh_tokens`, deactivates owned `webhooks`, soft-deletes personal tasks and solo owned projects, and enqueues deletion of personal task attachments.

Two operational privacy questions must be documented explicitly:
1. **Deleted data inside immutable encrypted backups:** Daily PostgreSQL (`.dump.age`) and MinIO (`.tar.gz.age`) backups are immutable encrypted archives replicated off-site ([ADR 0024](./0024-backup-and-recovery-policy.md), [ADR 0027](./0027-minio-offsite-backup-format.md)). We do not rewrite historical backup archives when a user deletes their account.
2. **Soft-deleted task/project comments in `GET /api/v1/me/export`:** `ExportUserProjects` and `ExportUserTasks` already exclude soft-deleted rows (`deleted_at IS NULL`), so `ExportUserComments` must have a consistent, explicitly documented policy.

---

## Decision

### 1. Deleted Data Lifecycle in Backups
- **Bounded retention window:** Data erased or anonymized via `DELETE /api/v1/me` (or soft-deleted tasks/projects purged by retention) remains encrypted inside historical local backups for up to `BACKUP_RETENTION_COUNT` days (default **7 days**) and inside off-site backups for up to `BACKUP_REMOTE_RETENTION_DAYS` days (default **30 days**), after which `prune-remote.sh` permanently removes expired archives.
- **No in-place archive rewriting:** Historical `.dump.age` and `.tar.gz.age` archives are treated as immutable; we do not decrypt, mutate, and re-upload past backups on account deletion.
- **Post-restore erasure procedure (if a disaster recovery restore occurs):**
  1. During disaster recovery, if a backup taken **before** a user's `DELETE /api/v1/me` request must be restored, the operator must **not** leave previously erased accounts active.
  2. Operators maintain an out-of-band erasure log (user ID + deletion timestamp, without PII) or inspect `audit_logs` / incident notes from before the outage, and immediately re-run account anonymization / deletion for any affected `user_id` before reopening public traffic through Caddy.

### 2. `DELETE /api/v1/me` Behavior Summary
- Requires current password re-authentication (`401` on mismatch).
- Blocks (`409`) if the user is the last active `admin` or owns any shared project with other members ([ADR 0026](./0026-owned-projects-on-account-deletion.md)).
- Immediately revokes sessions, deactivates webhooks, deletes personal tags/attachments, soft-deletes personal tasks and solo projects, and anonymizes the `users` tombstone row in a single ACID transaction.
- Shared project records and `audit_logs` remain intact for collaborators and security auditing, attributed to `"Deleted User"` with zero PII.

### 3. `GET /api/v1/me/export` Policy for `ExportUserComments`
- **Decision (aligned with Task D2):** `ExportUserComments` **excludes** comments belonging to soft-deleted tasks (`t.deleted_at IS NULL`) or soft-deleted projects (`t.project_id IS NULL OR p.deleted_at IS NULL`).
- **Rationale:** Matches `ExportUserProjects` and `ExportUserTasks` so `GET /api/v1/me/export` returns a self-consistent snapshot of the user's active data without orphaned comment references to soft-deleted tasks/projects.

---

## Consequences

### Positive
- Clear, honest privacy disclosure for operators and reviewers regarding immutable encrypted backups (`<= BACKUP_REMOTE_RETENTION_DAYS`, default 30d).
- Consistent soft-delete semantics across all `GET /api/v1/me/export` queries (`ExportUserProjects`, `ExportUserTasks`, `ExportUserComments`), enforced statically by `TestQueriesSoftDeleteLint`.

### Negative / Trade-offs
- In the rare event of a full disaster recovery restore from an older snapshot, re-applying recent account erasures is a manual operator step rather than an automated replay.

---

## References
- [ADR 0024: Backup and Disaster Recovery Policy](./0024-backup-and-recovery-policy.md)
- [ADR 0025: Data Retention and Account Deletion Policy](./0025-data-retention-and-account-deletion.md)
- [ADR 0026: Owned Projects Handling on Account Deletion](./0026-owned-projects-on-account-deletion.md)
- [ADR 0027: MinIO Off-Site Backup Encryption and Storage Format](./0027-minio-offsite-backup-format.md)
