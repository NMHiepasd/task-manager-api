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
| 2026-12-10 08:48:36Z | `56899f6` | `task_manager_backup_20261210_084723Z.dump.age` (local prod `backup`, 101,042 tasks, `age v1.4.0`, Docker `29.10.1`) | 2.6M | `15` (`dirty=false`) | decrypt 0s + restore 5s (drill: 11s) | PASS |

### Latest Drill Summary (`56899f6`)

* **Date (UTC):** `2026-12-10 08:48:36Z` (`56899f6`)
* **Dump:** `task_manager_backup_20261210_084723Z.dump.age` (`2.6M`, 101,042 tasks, `age v1.4.0`, Docker `29.10.1`)
* **Verification:** Migration version `15` (`dirty=false`), decrypt `0s` + restore `5s` (total drill: `11s`), `PASS`

### Historical Plaintext Drill Output (`4182767`)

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

Executed via [`scripts/restore-minio-drill.sh`](../../scripts/restore-minio-drill.sh) (retaining historical `Cloudflare R2` drill and adding encrypted `.tar.gz.age` `local MinIO remote` drill per [ADR-0027](../adr/0027-minio-offsite-backup-format.md)):

| Date (UTC) | Commit | Environment | Tools | Archive / Snapshot | Objects | Size | Download + Decrypt + Mirror | Sample SHA-256 | Result |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 2026-12-06 15:40:06Z | `e51effb` | `Cloudflare R2` | `rclone 1.69.1`, `mc` | `task-attachments_backup_20261206_152812Z` (legacy plaintext dir) | 13 | 17K | 3s + — + 0s | Match | PASS |
| 2026-12-10 03:12:17Z | `5aec90d` | `local MinIO remote` | `age v1.4.0`, `rclone 1.69.1`, Docker `29.10.1` | `task-attachments_backup_20261210_031215Z.tar.gz.age` | 2 | 4.0K archive (33K extracted) | 2s + 0s + 1s | Match | PASS |
| 2026-12-10 08:46:07Z | `56899f6` | `local MinIO remote` | `age v1.4.0`, `rclone 1.69.1`, Docker `29.10.1` | `task-attachments_backup_20261210_084559Z.tar.gz.age` | 2 | 4.0K archive (33K extracted) | 2s + 0s + 1s | Match | PASS |

### Latest MinIO Drill Summary (`56899f6`)

* **Date (UTC):** `2026-12-10 08:46:07Z` (`56899f6`, `local MinIO remote`)
* **Archive:** `task-attachments_backup_20261210_084559Z.tar.gz.age` (`4.0K` archive / `33K` extracted, 2 objects)
* **Verification:** Download `2s` + decrypt `0s` + mirror `1s`, sample SHA-256 `Match`, `PASS`

### Historical Encrypted MinIO Drill Output (`5aec90d`, `local MinIO remote`)

```text
========================================================================
  TASK MANAGER API - MINIO OFF-SITE RESTORE DRILL
  Date:   2026-12-10 03:12:17Z
  Commit: 5aec90d
========================================================================
[1/5] Finding newest MinIO archive in 'localminio:task-manager-backups/minio/'... OK (task-attachments_backup_20261210_031215Z.tar.gz.age)
[2/5] Downloading archive and checksum from off-site remote... OK (4.0K, 2s)
[3/5] Verifying checksum, decrypting, and extracting archive... OK (2 objects, archive=4.0K, extracted=33K, 0s)
[4/5] Starting ephemeral MinIO & mirroring to 'drill-restore-944'... OK (1s)
[5/5] Verifying object count and sample SHA-256 checksum... OK (objects=2, sample=match (tasks/demo/sample1.txt))
========================================================================
RESULT: PASS (archive=task-attachments_backup_20261210_031215Z.tar.gz.age, objects=2, archive_size=4.0K, extracted_size=33K, download_seconds=2s, decrypt_seconds=0s, restore_seconds=1s)
========================================================================
```

### Historical Plaintext MinIO Drill Output (`Cloudflare R2`, `e51effb`)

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
