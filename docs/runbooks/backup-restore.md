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
| `BACKUP_AGE_RECIPIENT` | *(empty)* | `age` public key (`age1...`) to encrypt dumps into `.dump.age` |
| `BACKUP_ALLOW_UNENCRYPTED` | `false` | Allow unencrypted `.dump` when `BACKUP_AGE_RECIPIENT` is empty (unsafe in prod) |
| `BACKUP_AGE_IDENTITY_FILE` | *(empty)* | Path to `age` private key file used by `restore-drill.sh` to decrypt `.dump.age` |

### Provisioning & Rotating Read-Only MinIO Credentials (`backup_s3_ro`)

The `backup` service must **never** use the root `S3_ACCESS_KEY` (`task_s3_admin`). Provision a read-only policy and dedicated user/service account scoped strictly to `${S3_BUCKET_NAME}`:

```bash
# 1. Define a read-only policy for task-attachments
cat <<'EOF' > /tmp/backup-ro-policy.json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:GetBucketLocation", "s3:ListBucket"],
      "Resource": ["arn:aws:s3:::task-attachments"]
    },
    {
      "Effect": "Allow",
      "Action": ["s3:GetObject"],
      "Resource": ["arn:aws:s3:::task-attachments/*"]
    }
  ]
}
EOF

# 2. Apply policy and create read-only user inside the MinIO container
docker cp /tmp/backup-ro-policy.json task_manager_minio_prod:/tmp/backup-ro-policy.json
docker exec task_manager_minio_prod sh -c '
  mc alias set admin http://127.0.0.1:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
  mc admin policy create admin task-attachments-ro /tmp/backup-ro-policy.json
  mc admin user add admin backup_s3_ro "<STRONG_BACKUP_S3_SECRET_KEY>"
  mc admin policy attach admin task-attachments-ro --user backup_s3_ro
  rm -f /tmp/backup-ro-policy.json
'
```

**Verify least privilege** (read succeeds; write & delete return `Access Denied`):

```bash
docker exec task_manager_minio_prod sh -c '
  mc alias set ro http://127.0.0.1:9000 backup_s3_ro "<STRONG_BACKUP_S3_SECRET_KEY>" >/dev/null
  mc ls ro/task-attachments
  # Must fail with Access Denied:
  echo test | mc pipe ro/task-attachments/_write_probe.txt
'
```

**Credential rotation procedure:**
1. Create a new service account under `backup_s3_ro` (`mc admin user svcacct add admin backup_s3_ro --access-key <NEW_AK> --secret-key <NEW_SK>`) or update `backup_s3_ro`'s password (`mc admin user add admin backup_s3_ro <NEW_SK>`).
2. Update `BACKUP_S3_ACCESS_KEY` / `BACKUP_S3_SECRET_KEY` in `.env` and recreate the `backup` container (`docker compose -f docker-compose.prod.yml up -d --force-recreate backup`).
3. Verify the next backup succeeds (`/backups/last_success` updated) and revoke the old service account (`mc admin user svcacct remove admin <OLD_AK>`).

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

`scripts/backup-minio.sh` uses `mc mirror` to copy the attachment bucket, packs it into a `.tar.gz` archive, encrypts it client-side with `age` (`*.tar.gz.age` + `.sha256` per [ADR-0027](../adr/0027-minio-offsite-backup-format.md)), and prunes older archives beyond `BACKUP_RETENTION_COUNT`.

### Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `BACKUP_DIR` | `./backups/minio` | Destination directory for MinIO snapshots |
| `BACKUP_RETENTION_COUNT` | `7` | Number of newest snapshots to retain |
| `S3_ENDPOINT` | `minio:9000` | MinIO endpoint (`host:port`) |
| `S3_BUCKET_NAME` | `task-attachments` | Attachment bucket name |
| `BACKUP_S3_ACCESS_KEY` | `backup_s3_ro` | Least-privilege read-only MinIO access key (falls back to `S3_ACCESS_KEY`) |
| `BACKUP_S3_SECRET_KEY` | *(required)* | Read-only MinIO secret key (never printed to logs; falls back to `S3_SECRET_KEY`) |
| `S3_USE_SSL` | `false` | Set `true` for HTTPS endpoints |
| `DOCKER_NETWORK` | *(auto-detected)* | Docker network for `mc` container when `mc` is not installed locally |
| `BACKUP_AGE_RECIPIENT` | *(empty)* | `age` public key (`age1...`) to encrypt the archive into `.tar.gz.age` |
| `BACKUP_ALLOW_UNENCRYPTED` | `false` | Allow unencrypted `.tar.gz` when `BACKUP_AGE_RECIPIENT` is empty |
| `BACKUP_REQUIRE_ENCRYPTION` | `false` | Fail when `BACKUP_AGE_RECIPIENT` is empty (enforced automatically when `APP_ENV=production`) |

### Provisioning & Rotating Read-Only MinIO Credentials (`backup_s3_ro`)

The `backup` service must **never** use the root `S3_ACCESS_KEY` (`task_s3_admin`). Provision a read-only policy and dedicated user/service account scoped strictly to `${S3_BUCKET_NAME}`:

```bash
# 1. Define a read-only policy for task-attachments
cat <<'EOF' > /tmp/backup-ro-policy.json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:GetBucketLocation", "s3:ListBucket"],
      "Resource": ["arn:aws:s3:::task-attachments"]
    },
    {
      "Effect": "Allow",
      "Action": ["s3:GetObject"],
      "Resource": ["arn:aws:s3:::task-attachments/*"]
    }
  ]
}
EOF

# 2. Apply policy and create read-only user inside the MinIO container
docker cp /tmp/backup-ro-policy.json task_manager_minio_prod:/tmp/backup-ro-policy.json
docker exec task_manager_minio_prod sh -c '
  mc alias set admin http://127.0.0.1:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
  mc admin policy create admin task-attachments-ro /tmp/backup-ro-policy.json
  mc admin user add admin backup_s3_ro "<STRONG_BACKUP_S3_SECRET_KEY>"
  mc admin policy attach admin task-attachments-ro --user backup_s3_ro
  rm -f /tmp/backup-ro-policy.json
'
```

**Verify least privilege** (read succeeds; write & delete return `Access Denied`):

```bash
docker exec task_manager_minio_prod sh -c '
  mc alias set ro http://127.0.0.1:9000 backup_s3_ro "<STRONG_BACKUP_S3_SECRET_KEY>" >/dev/null
  mc ls ro/task-attachments
  # Must fail with Access Denied:
  echo test | mc pipe ro/task-attachments/_write_probe.txt
'
```

**Credential rotation procedure:**
1. Create a new service account under `backup_s3_ro` (`mc admin user svcacct add admin backup_s3_ro --access-key <NEW_AK> --secret-key <NEW_SK>`) or update `backup_s3_ro`'s password (`mc admin user add admin backup_s3_ro <NEW_SK>`).
2. Update `BACKUP_S3_ACCESS_KEY` / `BACKUP_S3_SECRET_KEY` in `.env` and recreate the `backup` container (`docker compose -f docker-compose.prod.yml up -d --force-recreate backup`).
3. Verify the next backup succeeds (`/backups/last_success` updated) and revoke the old service account (`mc admin user svcacct remove admin <OLD_AK>`).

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

Verify the SHA-256 checksum, decrypt and extract the `.tar.gz.age` archive, then mirror into the target bucket:

```bash
cd ./backups/minio
sha256sum -c task-attachments_backup_YYYYMMDD_HHMMSSZ.tar.gz.age.sha256
mkdir -p /tmp/minio-restore
age -d -i /path/to/age-identity.txt task-attachments_backup_YYYYMMDD_HHMMSSZ.tar.gz.age | tar -xzf - -C /tmp/minio-restore
mc alias set prod http://minio:9000 "$S3_ACCESS_KEY" "$S3_SECRET_KEY"
mc mirror --overwrite /tmp/minio-restore "prod/${S3_BUCKET_NAME}"
```

To run an automated end-to-end MinIO off-site restore drill (against an ephemeral local MinIO container):

```bash
BACKUP_AGE_IDENTITY_FILE=/path/to/age-identity.txt ./scripts/restore-minio-drill.sh --remote localminio:task-manager-backups
```

> **Measured Archive Size (2026-12-10, `local MinIO remote`, commit `5aec90d`):** `33K` uncompressed attachment fixture (`2` objects) packed & encrypted into a **`4.0K`** `.tar.gz.age` archive (`age v1.4.0`, `rclone 1.69.1`). For already-compressed attachments (JPEG/PNG/PDF), expect ~1:1 size with negligible `age` framing overhead; each day uploads a single encrypted file instead of an unarchived directory tree.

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

---

## 6. Backup Encryption (`age`) & Least-Privilege `backup_ro` Role

### Generating & Verifying the `age` Key Pair (Off-Host)

Never store the `age` private key (`AGE-SECRET-KEY-...`) inside the production Compose stack, `.env`, or Git.

1. Generate a key pair on a trusted operator workstation:
   ```bash
   age-keygen -o backup-age-key.txt
   chmod 600 backup-age-key.txt
   ```
2. **Verify encryption + decryption immediately** before storing the key offline:
   ```bash
   PUBKEY=$(grep '^# public key:' backup-age-key.txt | awk '{print $4}')
   echo "verify-age-key" | age -r "$PUBKEY" -o /tmp/test.age
   age -d -i backup-age-key.txt /tmp/test.age
   rm -f /tmp/test.age
   ```
3. Store `backup-age-key.txt` in an offline vault / password manager / hardware backup, and put only the public key (`age1...`) into `BACKUP_AGE_RECIPIENT` in `.env`.
4. To run a restore drill against an encrypted `.dump.age` file:
   ```bash
   BACKUP_AGE_IDENTITY_FILE=/path/to/backup-age-key.txt ./scripts/restore-drill.sh ./backups/task_manager_backup_YYYYMMDD_HHMMSSZ.dump.age
   ```

### One-Step Off-Site Restore Drill (`scripts/restore-from-offsite.sh`)

To automatically fetch the newest backup from the off-site remote, verify its SHA-256 checksum, decrypt it, and run `restore-drill.sh` against an ephemeral PostgreSQL container:

```bash
RCLONE_REMOTE=offsite:task-manager-backups \
BACKUP_AGE_IDENTITY_FILE=/path/to/backup-age-key.txt \
./scripts/restore-from-offsite.sh
```

### Provisioning `backup_ro` on an Existing Database

Fresh PostgreSQL volumes provision `backup_ro` automatically via `deploy/postgres/init-backup-role.sh` (mounted at `/docker-entrypoint-initdb.d/01-backup-role.sh`). On an **existing** database volume, run the script once after setting `BACKUP_DB_PASSWORD`:

```bash
docker compose -f docker-compose.prod.yml exec -T -e BACKUP_DB_PASSWORD="<strong-password>" db \
  bash -s < deploy/postgres/init-backup-role.sh
```

---

## 7. Full Disaster Recovery on a Fresh Host (Off-Site)

Follow this exact sequence when rebuilding the single-node production stack on a brand-new server:

1. **Stage secrets and encryption key (do not commit):**
   - Clone the repository and create `.env` from `.env.example` with production secrets (`DB_PASSWORD`, `BACKUP_DB_PASSWORD`, `BACKUP_AGE_RECIPIENT`, `JWT_SECRET`, `REDIS_PASSWORD`, `CACHE_REDIS_PASSWORD`, `S3_SECRET_KEY`, `WEBHOOK_ENCRYPTION_KEYS`, `RCLONE_REMOTE`).
   - Create `deploy/offsite-sync/secrets/rclone.conf` (from `rclone.conf.example`) and `deploy/alertmanager/secrets/slack_webhook_url`. `docker-compose.prod.yml` mounts `rclone.conf` with `bind.create_host_path: false` and `offsite-sync/entrypoint.sh` exits immediately with a clear error if `rclone.conf` is missing, empty, or accidentally created as a directory.
   - Metrics volumes are isolated: `backup` writes to `backup_metrics_prod` (`/var/lib/backup-metrics`, served on `:9105/metrics`), while `offsite-sync` writes to `offsite_metrics_prod` (`/var/lib/offsite-metrics`, mounted `:ro` into `backup` at `/var/lib/offsite-metrics` and served on `:9106/metrics` for Prometheus scraping).
   - Copy your offline `age` private key (`backup-age-key.txt`, mode `0600`) to a temporary operator path (e.g. `/root/backup-age-key.txt`). Delete it from the host after recovery completes.

2. **Download, verify, and decrypt the latest PostgreSQL backup:**
   ```bash
   mkdir -p /tmp/dr-restore
   LATEST=$(rclone lsf "${RCLONE_REMOTE}/postgres" --config deploy/offsite-sync/secrets/rclone.conf --files-only | grep -E '\.dump(\.age)?$' | sort -r | head -n 1)
   rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST}" "/tmp/dr-restore/${LATEST}" --config deploy/offsite-sync/secrets/rclone.conf
   rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST}.sha256" "/tmp/dr-restore/${LATEST}.sha256" --config deploy/offsite-sync/secrets/rclone.conf
   (cd /tmp/dr-restore && sha256sum -c "${LATEST}.sha256")
   age -d -i /root/backup-age-key.txt -o /tmp/dr-restore/restore.dump "/tmp/dr-restore/${LATEST}"
   ```

3. **Start PostgreSQL and restore the database:**
   ```bash
   docker compose -f docker-compose.prod.yml up -d db
   # Wait until db is healthy, then restore:
   docker compose -f docker-compose.prod.yml exec -T db pg_restore \
     -U "${DB_USER:-postgres}" -d "${DB_NAME:-task_manager}" \
     --clean --if-exists --no-owner --no-privileges --exit-on-error < /tmp/dr-restore/restore.dump
   # Ensure backup_ro password matches .env:
   docker compose -f docker-compose.prod.yml exec -T -e BACKUP_DB_PASSWORD="$BACKUP_DB_PASSWORD" db \
     bash -s < deploy/postgres/init-backup-role.sh
   ```

4. **Start MinIO and restore attachments:**
   ```bash
   docker compose -f docker-compose.prod.yml up -d minio
   LATEST_MINIO=$(rclone lsf "${RCLONE_REMOTE}/minio" --config deploy/offsite-sync/secrets/rclone.conf --files-only | grep -E '\.tar\.gz\.age$' | sort -r | head -n 1)
   rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_MINIO}" "/tmp/dr-restore/${LATEST_MINIO}" --config deploy/offsite-sync/secrets/rclone.conf
   rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_MINIO}.sha256" "/tmp/dr-restore/${LATEST_MINIO}.sha256" --config deploy/offsite-sync/secrets/rclone.conf
   (cd /tmp/dr-restore && sha256sum -c "${LATEST_MINIO}.sha256")
   mkdir -p /tmp/dr-restore/minio
   age -d -i "$BACKUP_AGE_IDENTITY_FILE" "/tmp/dr-restore/${LATEST_MINIO}" | tar -xzf - -C /tmp/dr-restore/minio
   # Mirror restored files into MinIO bucket (using mc inside the backup container or host mc):
   docker compose -f docker-compose.prod.yml run --rm --no-deps -v /tmp/dr-restore/minio:/restore:ro backup \
     sh -c 'mc alias set prod "http://${S3_ENDPOINT}" "${S3_ACCESS_KEY}" "${S3_SECRET_KEY}" && mc mb --ignore-existing "prod/${S3_BUCKET_NAME}" && mc mirror --overwrite /restore "prod/${S3_BUCKET_NAME}"'
   ```

5. **Bring up the full stack and verify:**
   ```bash
   docker compose -f docker-compose.prod.yml up -d
   docker compose -f docker-compose.prod.yml ps
   curl -fsS http://localhost/readyz
   # Remove temporary decrypted dump and private key from the host:
   rm -rf /tmp/dr-restore /root/backup-age-key.txt
   ```
