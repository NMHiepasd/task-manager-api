# PostgreSQL Restore Drill Log

This document records verified PostgreSQL restore drills executed with [`scripts/restore-drill.sh`](../../scripts/restore-drill.sh) to provide empirical **RTO (Recovery Time Objective)** evidence.

## How to Run a Restore Drill

Ensure at least one `.dump` file exists in `./backups/` (created by `scripts/backup-db.sh`).

**Linux / macOS:**

```bash
./scripts/restore-drill.sh
```

**Windows PowerShell (via Git Bash):**

```powershell
& "C:\Program Files\Git\bin\bash.exe" -c "./scripts/restore-drill.sh"
```

To test a specific dump file:

```bash
./scripts/restore-drill.sh ./backups/task_manager_backup_YYYYMMDD_HHMMSSZ.dump
```

---

## Recorded Drills

| Date (UTC) | Commit | Dump File | Dump Size | Migration Version | Restore Time (RTO) | Result |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 2026-12-01 14:40:06Z | `4182767` | `task_manager_backup_20261129_105721Z.dump` | 52K | `13` (`dirty=false`) | 1s (total drill: 6s) | PASS |
| 2026-12-06 15:23:23Z | `e51effb` | `task_manager_backup_20261206_140042Z.dump.age` (off-site) | 320K | `14` (`dirty=false`) | download 5s + decrypt 1s + restore 1s (drill: 11s) | PASS |
| 2026-12-06 ~15:29Z | `e51effb` | Encrypted off-site dump (100k+ seeded tasks) | 2.6M | `14` (`dirty=false`) | decrypt 0s + restore 5s | PASS |

### Latest Drill Output

```text
========================================================================
  TASK MANAGER API - POSTGRES RESTORE DRILL
  Date:      2026-12-01 14:40:06Z
  Commit:    4182767
  Dump file: ./backups/task_manager_backup_20261129_105721Z.dump (52K)
========================================================================
[1/4] Verifying SHA-256 checksum... OK
[2/4] Starting temporary PostgreSQL container (task_manager_restore_drill_2003)... OK
[3/4] Restoring dump with pg_restore... OK (1s)
[4/4] Verifying schema_migrations, table counts, and foreign-key integrity...
    Migration version: 13 (dirty=false)
    Row counts:        users=8, projects=0, tasks=7, task_comments=0, task_attachments=4, webhooks=4, outbox_events=11
    FK integrity:      0 orphan records
    Restore time:      1s (total drill: 6s)
========================================================================
RESULT: PASS (restore_seconds=1s, dump_size=52K, commit=4182767)
========================================================================
```

---

## MinIO Off-Site Restore Drills

Executed via [`scripts/restore-minio-drill.sh`](../../scripts/restore-minio-drill.sh) against the Cloudflare R2 off-site remote:

| Date (UTC) | Commit | Snapshot | Objects | Size | Download + Mirror | Sample SHA-256 | Result |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 2026-12-06 15:40:06Z | `e51effb` | `task-attachments_backup_20261206_152812Z` | 13 | 17K | 3s + 0s | Match | PASS |

```text
========================================================================
  TASK MANAGER API - MINIO OFF-SITE RESTORE DRILL
  Date:   2026-12-06 15:40:06Z
  Commit: e51effb
========================================================================
[1/4] Finding newest MinIO snapshot in 'offsite:task-manager-backups/minio/'... OK (task-attachments_backup_20261206_152812Z)
[2/4] Downloading snapshot from off-site remote... OK (13 objects, 17K, 3s)
[3/4] Starting ephemeral MinIO & mirroring to 'drill-restore-1631'... OK (0s)
[4/4] Verifying object count and sample SHA-256 checksum... OK (objects=13, sample=match (tasks/01a22635-5b9d-77ab-bf20-ed6de5090e33/48f3767d-5293-4421-baf3-c6a2165ba06a_smoke_upload.txt))
========================================================================
RESULT: PASS (snapshot=task-attachments_backup_20261206_152812Z, objects=13, size=17K, download_seconds=3s, restore_seconds=0s)
========================================================================
```
