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
| *(pending)* | | | | | | |

### Latest Drill Output

```text
Paste the output of ./scripts/restore-drill.sh here after running it on the production host.
```
