# ADR 0027: MinIO Off-Site Backup Encryption and Storage Format

## Status
Accepted (amends [ADR 0024](./0024-backup-and-recovery-policy.md))

## Context

Under [ADR 0024](./0024-backup-and-recovery-policy.md), PostgreSQL backups (`scripts/backup-db.sh`) are encrypted client-side with `age` (`.dump.age` + `.sha256`) inside the `backup` container before `offsite-sync` replicates them via `rclone copy`.

However, the current MinIO backup pipeline has three gaps:
1. **Unencrypted off-site replication:** `scripts/backup-minio.sh` mirrors `task-attachments` into a plaintext directory (`task-attachments_backup_<TIMESTAMP>/`), and `deploy/offsite-sync/sync.sh` runs `rclone copy "${BACKUP_ROOT}/minio" "${RCLONE_REMOTE}/minio"`, uploading unencrypted attachment files to the remote bucket.
2. **Redundant full-snapshot uploads:** Retaining `N` daily `mc mirror` directories locally causes `rclone copy` to store and re-verify `N` unarchived directory trees.
3. **Unsafe remote pruning (`modtime` bug):** `deploy/offsite-sync/prune-remote.sh` runs `rclone delete "$RCLONE_REMOTE" --min-age "${BACKUP_REMOTE_RETENTION_DAYS}d"`, which evaluates individual object `modtime` rather than snapshot age—risking partial deletion of older files inside newer snapshots.

Before modifying the backup, sync, prune, and restore scripts (Tasks F2a/F2b), we must choose an encryption and storage layout that preserves our single-node, zero-cost, least-privilege boundary (`backup` on `backend` `internal: true` with public-key-only `age` encryption; `offsite-sync` on `offsite_egress` with `/backups:ro`).

---

## Options Considered

| Criterion | Option A: Daily `tar.gz` + `age` Archive | Option B: `rclone crypt` Mirror + Bucket Versioning / Object Lock | Option C: `restic` Repository |
| :--- | :--- | :--- | :--- |
| **Daily Upload Bandwidth** | $O(N)$ full encrypted archive per day | $O(\Delta)$ incremental (only new/changed objects) | $O(\Delta)$ chunk-level deduplication |
| **Remote Storage Usage** | $K \times N$ ($K$ retained daily archives) | $1 \times N$ + retained object versions | $1 \times N$ + delta chunks |
| **Restore Complexity** | **Low** — `rclone copy` 1 file, `sha256sum -c`, `age -d \| tar -xz`, `mc mirror` | **Medium-High** — requires `rclone` `crypt` config + provider-specific versioned restore | **Medium** — requires `restic` CLI, repo lock handling (`restic unlock`), and `restic restore` |
| **Key Management** | **Reuses existing `age` keys** (`BACKUP_AGE_RECIPIENT` / `BACKUP_AGE_IDENTITY_FILE`) | Adds new `rclone crypt` password + salt in `rclone.conf` (held by `offsite-sync`) | Adds new `RESTIC_PASSWORD` secret |
| **Container & Trust Boundary** | **No new binaries or secrets** (`tar` + `age` already in `backup`; `offsite-sync` stays `/backups:ro` with zero decryption keys) | Plaintext remains in `/backups/minio` on shared volume; `offsite-sync` holds encryption key | Requires installing `restic` in `backup`/`offsite-sync` and coordinating repo locks across `internal: true` |
| **Remote Provider Portability** | **100% portable** (works identically on R2, S3, B2, and local MinIO) | Relies on remote bucket versioning / Object Lock support | Portable across S3/rclone backends |

### Option A: Daily `tar.gz` + `age` Archive (Recommended)
- `scripts/backup-minio.sh` mirrors `task-attachments` into a temporary directory, packages it into `task-attachments_backup_<TIMESTAMP>.tar.gz`, encrypts it with `age -r "$BACKUP_AGE_RECIPIENT"` to `.tar.gz.age`, generates `.tar.gz.age.sha256`, and removes the temporary plaintext directory.
- `deploy/offsite-sync/sync.sh` copies only `*.tar.gz.age` and `*.tar.gz.age.sha256` from `${BACKUP_ROOT}/minio` and **refuses to run** if any unencrypted snapshot files/directories are present.
- `deploy/offsite-sync/prune-remote.sh` parses the `YYYYMMDD` snapshot timestamp from the filename (rather than object `modtime`) to delete only expired archives + `.sha256` sidecars.

### Option B: `rclone crypt` + Remote Versioning / Object Lock
- Minimizes bandwidth and remote storage, but breaks our `age`-only key model, leaves plaintext on `backups_prod`, puts encryption keys inside `offsite-sync`, and couples restore procedures to provider-specific S3 versioning APIs.

### Option C: `restic`
- Best deduplication for large, slowly changing datasets, but requires adding `restic` to container images, managing a new `RESTIC_PASSWORD` secret, and handling repository lock files when `backup` has no Internet egress and `offsite-sync` mounts `/backups:ro`.

---

## Decision

We adopt **Option A: Daily `tar.gz` + `age` Archive** (`task-attachments_backup_<TIMESTAMP>.tar.gz.age` + `.sha256`).

### Rationale
1. **Unified Key Management:** Reuses the existing `BACKUP_AGE_RECIPIENT` (public key in `backup`) and `BACKUP_AGE_IDENTITY_FILE` (offline private key for restore) from [ADR 0024](./0024-backup-and-recovery-policy.md), introducing zero new secrets.
2. **Strict Trust Boundary:** Attachments are encrypted inside the `internal: true` `backup` container before touching `backups_prod`; `offsite-sync` never sees plaintext attachments or decryption keys.
3. **Deterministic Restore & Safe Pruning:** Restoring MinIO follows the exact same `sha256sum -c` + `age -d` flow as PostgreSQL `.dump.age` backups, and filename-based timestamp pruning eliminates the `rclone delete --min-age` `modtime` bug.
4. **Right-Sized for Single-Node Portfolio Scope:** Zero new container dependencies and zero cloud-specific features (works identically against a local MinIO remote or Cloudflare R2).

---

## Consequences

### Positive
- Zero plaintext attachment data can leave the host or sit unencrypted on `backups_prod`.
- `scripts/restore-minio-drill.sh` and `scripts/restore-from-offsite.sh` can verify integrity and decrypt offline using only `age` + `tar` + `mc`.
- Remote pruning is snapshot-atomic (by filename date) rather than object-`modtime`-based.

### Negative / Trade-offs
- Daily upload bandwidth and remote storage scale as $O(K \times N)$ with total attachment size $N$ and retention count $K$.
- **Upgrade Trigger:** If `task-attachments` grows beyond a few gigabytes where daily full uploads become impractical, migrate to **Option C (`restic`)** or **Option B (`rclone crypt` + bucket versioning)** in a superseding ADR.

---

## References
- [ADR 0024: Backup and Disaster Recovery Policy](./0024-backup-and-recovery-policy.md)
- [Backup & Restore Runbook](../runbooks/backup-restore.md)
