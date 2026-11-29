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
