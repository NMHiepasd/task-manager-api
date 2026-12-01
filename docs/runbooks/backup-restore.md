# Backup & Restore Runbook

This runbook documents how to back up and restore the Task Manager API PostgreSQL database (and will be extended with MinIO attachment backups and automated scheduling).

## 1. PostgreSQL Backup (`scripts/backup-db.sh`)

`scripts/backup-db.sh` creates a PostgreSQL custom-format (`pg_dump -Fc`) archive with a UTC timestamp, generates a `.sha256` checksum file, and prunes backups beyond `BACKUP_RETENTION_COUNT`.

### Execution Modes

| Mode | When used | Requirements |
| :--- | :--- | :--- |
| **Network mode** | `DB_HOST` is non-empty (recommended for in-network backup container) | `pg_dump` in `PATH`; credentials via `PGPASSWORD`, `DB_PASSWORD`, or `~/.pgpass` |
| **Docker exec mode** | `DB_HOST` is empty (manual run from host) | `docker` CLI; running container `CONTAINER_NAME` |

### Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `BACKUP_DIR` | `./backups` | Destination directory for `.dump` and `.sha256` files |
| `BACKUP_RETENTION_COUNT` | `7` | Number of newest backups to retain (must be a positive integer) |
| `DB_HOST` | *(empty)* | PostgreSQL hostname; enables direct network mode when set |
| `DB_PORT` | `5432` | PostgreSQL port (used in network mode) |
| `DB_USER` | `postgres` | PostgreSQL username |
| `DB_NAME` | `task_manager` | PostgreSQL database name |
| `DB_PASSWORD` / `PGPASSWORD` | *(empty)* | Password for network mode (never printed to logs) |
| `CONTAINER_NAME` | `task_manager_db` | Target container for `docker exec` mode (e.g. `task_manager_db_prod` in prod) |

### Usage Examples

Dry run (validates arguments and prints target paths without touching DB or disk):

```bash
./scripts/backup-db.sh --dry-run
```

Manual backup against production container from host:

```bash
CONTAINER_NAME=task_manager_db_prod BACKUP_DIR=/var/backups/task-manager ./scripts/backup-db.sh
```

Direct network backup (used by automated backup containers without mounting Docker socket):

```bash
DB_HOST=db DB_PORT=5432 DB_USER=postgres DB_NAME=task_manager DB_PASSWORD="<secret>" \
  BACKUP_DIR=/backups ./scripts/backup-db.sh
```

## 2. Verifying Backup Integrity

Verify the SHA-256 checksum before restoring:

```bash
(cd /var/backups/task-manager && sha256sum -c task_manager_backup_YYYYMMDD_HHMMSSZ.dump.sha256)
```

## 3. PostgreSQL Restore

1. Verify the checksum as shown above.
2. Stop the `api` service (or ensure no writes are occurring) if restoring into the live database:
   ```bash
   docker compose -f docker-compose.prod.yml stop api
   ```
3. Restore using `scripts/restore-db.sh` (or `pg_restore` directly):
   ```bash
   CONTAINER_NAME=task_manager_db_prod ./scripts/restore-db.sh /var/backups/task-manager/task_manager_backup_YYYYMMDD_HHMMSSZ.dump
   ```
4. Verify schema migration version and row counts:
   ```bash
   docker compose -f docker-compose.prod.yml exec -T db psql -U postgres -d task_manager -c "SELECT version, dirty FROM schema_migrations;"
   docker compose -f docker-compose.prod.yml exec -T db psql -U postgres -d task_manager -c "SELECT COUNT(*) AS users FROM users; SELECT COUNT(*) AS tasks FROM tasks;"
   ```
5. Start `api` again and verify `/readyz`:
   ```bash
   docker compose -f docker-compose.prod.yml start api
   ```

---

## 4. MinIO Attachment Backup (`scripts/backup-minio.sh`)

> [!IMPORTANT]
> **Consistency Requirement:** Always take the PostgreSQL dump (`scripts/backup-db.sh`) and the MinIO bucket snapshot (`scripts/backup-minio.sh`) **as close together in time as possible** (ideally back-to-back in the same backup job). If they drift significantly, restored DB `attachments` rows may reference objects that do not exist in the MinIO snapshot, or vice versa.

`scripts/backup-minio.sh` uses `mc mirror` to copy the attachment bucket into a timestamped snapshot directory (`<bucket>_backup_<UTC>`) and prunes older snapshots beyond `BACKUP_RETENTION_COUNT`.

### Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `BACKUP_DIR` | `./backups/minio` | Destination directory for MinIO snapshots |
| `BACKUP_RETENTION_COUNT` | `7` | Number of newest snapshots to retain |
| `S3_ENDPOINT` | `minio:9000` | MinIO endpoint (`host:port`) |
| `S3_BUCKET_NAME` | `task-attachments` | Attachment bucket name |
| `S3_ACCESS_KEY` | `task_s3_admin` | MinIO access key |
| `S3_SECRET_KEY` | *(required)* | MinIO secret key (never printed to logs) |
| `S3_USE_SSL` | `false` | Set `true` for HTTPS endpoints |
| `DOCKER_NETWORK` | *(auto-detected)* | Docker network for `mc` container when `mc` is not installed locally |

### Usage Examples

Dry run:

```bash
./scripts/backup-minio.sh --dry-run
```

Run from host against production stack (Linux / macOS):

```bash
S3_SECRET_KEY="<secret>" ./scripts/backup-minio.sh
```

Run from Windows PowerShell (via Git Bash):

```powershell
& "C:\Program Files\Git\bin\bash.exe" -c "S3_SECRET_KEY='<secret>' ./scripts/backup-minio.sh"
```

### Restoring MinIO Attachments

Mirror a snapshot back into the target bucket:

```bash
mc alias set prod http://minio:9000 "$S3_ACCESS_KEY" "$S3_SECRET_KEY"
mc mirror --overwrite ./backups/minio/task-attachments_backup_YYYYMMDD_HHMMSSZ "prod/${S3_BUCKET_NAME}"
```

---

## 5. Automated Scheduled Backups & Off-Site Sync (`docker-compose.prod.yml`)

The `backup` service (`deploy/backup/Dockerfile`) runs `crond` inside the production network (without mounting the Docker socket) and stores backups in a dedicated `backups_prod` volume mounted at `/backups`:

- **Schedule:** controlled by `BACKUP_CRON` (default `0 2 * * *`, daily at 02:00 UTC).
- **Marker & Healthcheck:** after both PostgreSQL and MinIO backups succeed, `/backups/last_success` is updated with the current Unix timestamp. `healthcheck.sh` fails (container becomes `unhealthy`) if the marker is missing or older than `BACKUP_MAX_AGE_HOURS` (default `26` hours).

### Off-Site Replication (`rclone` / `rsync`)

`backups_prod` protects against accidental deletes or DB corruption, but **not** against host disk failure. Sync `/backups` off-site regularly from the host (e.g., via `rsync` to another server or `rclone` to S3/Backblaze B2):

```bash
# Example 1: rsync from Docker volume mountpoint to a remote backup host
BACKUP_VOL_PATH="$(docker volume inspect -f '{{ .Mountpoint }}' task-manager-api_backups_prod)"
rsync -avz --delete "${BACKUP_VOL_PATH}/" backupuser@offsite-host:/srv/backups/task-manager/

# Example 2: rclone to encrypted remote object storage
rclone sync "${BACKUP_VOL_PATH}" remote-crypt:task-manager-backups/
```
