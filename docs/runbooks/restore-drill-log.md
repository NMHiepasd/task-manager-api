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
