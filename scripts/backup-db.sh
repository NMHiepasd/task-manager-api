#!/usr/bin/env bash
set -euo pipefail
umask 077

# Configuration from environment
BACKUP_DIR="${BACKUP_DIR:-./backups}"
BACKUP_RETENTION_COUNT="${BACKUP_RETENTION_COUNT:-7}"
CONTAINER_NAME="${CONTAINER_NAME:-task_manager_db}"
DB_HOST="${DB_HOST:-}"
DB_PORT="${DB_PORT:-5432}"
DB_USER="${DB_USER:-postgres}"
DB_NAME="${DB_NAME:-task_manager}"
BACKUP_AGE_RECIPIENT="${BACKUP_AGE_RECIPIENT:-}"
BACKUP_ALLOW_UNENCRYPTED="${BACKUP_ALLOW_UNENCRYPTED:-false}"
BACKUP_REQUIRE_ENCRYPTION="${BACKUP_REQUIRE_ENCRYPTION:-false}"
DRY_RUN=false

usage() {
    cat <<EOF
Usage: $(basename "$0") [--dry-run] [-h|--help]

Create a PostgreSQL custom-format (-Fc) backup with SHA-256 checksum and retention pruning.

Modes:
  - Network mode (when DB_HOST is set): runs pg_dump directly against DB_HOST:DB_PORT.
    Uses PGPASSWORD, DB_PASSWORD, or ~/.pgpass without logging credentials.
  - Docker exec mode (when DB_HOST is empty): runs pg_dump inside CONTAINER_NAME.

Environment variables:
  BACKUP_DIR              Destination directory (default: ./backups)
  BACKUP_RETENTION_COUNT  Number of newest backups to keep (default: 7)
  DB_HOST                 PostgreSQL host (enables direct network mode)
  DB_PORT                 PostgreSQL port (default: 5432)
  DB_USER                 PostgreSQL user (default: postgres)
  DB_NAME                 PostgreSQL database (default: task_manager)
  DB_PASSWORD             Password used if PGPASSWORD is unset (never logged)
  CONTAINER_NAME          Docker container name when DB_HOST is empty (default: task_manager_db)
  BACKUP_AGE_RECIPIENT    age public key (age1...) to encrypt the dump into .dump.age
  BACKUP_ALLOW_UNENCRYPTED Set true to allow plaintext .dump when BACKUP_AGE_RECIPIENT is empty
  BACKUP_REQUIRE_ENCRYPTION Set true (or APP_ENV=production) to fail when recipient is missing
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --dry-run)
            DRY_RUN=true
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Error: unknown argument '$1'" >&2
            usage >&2
            exit 2
            ;;
    esac
done

if ! [[ "$BACKUP_RETENTION_COUNT" =~ ^[1-9][0-9]*$ ]]; then
    echo "Error: BACKUP_RETENTION_COUNT must be a positive integer (got '$BACKUP_RETENTION_COUNT')" >&2
    exit 1
fi

if [[ -z "$BACKUP_AGE_RECIPIENT" && "$BACKUP_ALLOW_UNENCRYPTED" != "true" ]]; then
    if [[ "$BACKUP_REQUIRE_ENCRYPTION" == "true" || "${APP_ENV:-}" == "production" ]]; then
        echo "Error: BACKUP_AGE_RECIPIENT is required in production unless BACKUP_ALLOW_UNENCRYPTED=true" >&2
        exit 1
    fi
fi

if [[ -n "$BACKUP_AGE_RECIPIENT" && "$DRY_RUN" != "true" ]] && ! command -v age >/dev/null 2>&1; then
    echo "Error: age CLI not found in PATH but BACKUP_AGE_RECIPIENT is set" >&2
    exit 1
fi

TIMESTAMP="$(date -u +"%Y%m%d_%H%M%SZ")"
BACKUP_BASENAME="${DB_NAME}_backup_${TIMESTAMP}.dump"
BACKUP_FILE="${BACKUP_DIR}/${BACKUP_BASENAME}"
TEMP_FILE="${BACKUP_FILE}.tmp"
ENCRYPTED_BASENAME="${BACKUP_BASENAME}.age"
ENCRYPTED_FILE="${BACKUP_DIR}/${ENCRYPTED_BASENAME}"
TEMP_ENCRYPTED_FILE="${ENCRYPTED_FILE}.tmp"

if [[ -n "$BACKUP_AGE_RECIPIENT" ]]; then
    FINAL_BASENAME="$ENCRYPTED_BASENAME"
    FINAL_FILE="$ENCRYPTED_FILE"
else
    FINAL_BASENAME="$BACKUP_BASENAME"
    FINAL_FILE="$BACKUP_FILE"
fi
CHECKSUM_FILE="${FINAL_FILE}.sha256"

cleanup() {
    rm -f "$TEMP_FILE" "$TEMP_ENCRYPTED_FILE"
}
trap cleanup EXIT

compute_sha256() {
    local target_dir="$1"
    local target_name="$2"
    local out_file="$3"

    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$target_dir" && sha256sum "$target_name") > "$out_file"
    elif command -v shasum >/dev/null 2>&1; then
        (cd "$target_dir" && shasum -a 256 "$target_name") > "$out_file"
    else
        echo "Error: neither sha256sum nor shasum is available" >&2
        return 1
    fi
}

if [[ -n "$DB_HOST" ]]; then
    MODE_DESC="network (${DB_HOST}:${DB_PORT})"
else
    MODE_DESC="docker exec (${CONTAINER_NAME})"
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Mode:       ${MODE_DESC}"
    echo "[DRY-RUN] Database:   ${DB_NAME} (user: ${DB_USER})"
    echo "[DRY-RUN] Encryption: $(if [[ -n "$BACKUP_AGE_RECIPIENT" ]]; then echo "age (enabled)"; else echo "disabled"; fi)"
    echo "[DRY-RUN] Output:     ${FINAL_FILE}"
    echo "[DRY-RUN] Checksum:   ${CHECKSUM_FILE}"
    echo "[DRY-RUN] Retention:  keep newest ${BACKUP_RETENTION_COUNT} backup(s) in ${BACKUP_DIR}"
    exit 0
fi

mkdir -p "$BACKUP_DIR"

echo "==> Creating database backup for '${DB_NAME}' via ${MODE_DESC}..."
if [[ -n "$DB_HOST" ]]; then
    if ! command -v pg_dump >/dev/null 2>&1; then
        echo "Error: pg_dump not found in PATH for network mode" >&2
        exit 1
    fi
    if [[ -z "${PGPASSWORD:-}" && -n "${DB_PASSWORD:-}" ]]; then
        export PGPASSWORD="$DB_PASSWORD"
    fi
    pg_dump -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -Fc -d "$DB_NAME" > "$TEMP_FILE"
else
    if ! command -v docker >/dev/null 2>&1; then
        echo "Error: docker not found in PATH for container mode" >&2
        exit 1
    fi
    docker exec -i "$CONTAINER_NAME" pg_dump -U "$DB_USER" -Fc -d "$DB_NAME" > "$TEMP_FILE"
fi

if [[ ! -s "$TEMP_FILE" ]]; then
    echo "Error: backup file is empty; aborting" >&2
    exit 1
fi

if [[ -n "$BACKUP_AGE_RECIPIENT" ]]; then
    echo "==> Encrypting dump with age..."
    age -r "$BACKUP_AGE_RECIPIENT" -o "$TEMP_ENCRYPTED_FILE" "$TEMP_FILE"
    rm -f "$TEMP_FILE"
    if [[ ! -s "$TEMP_ENCRYPTED_FILE" ]]; then
        echo "Error: encrypted backup file is empty; aborting" >&2
        exit 1
    fi
    mv "$TEMP_ENCRYPTED_FILE" "$FINAL_FILE"
else
    mv "$TEMP_FILE" "$FINAL_FILE"
fi

compute_sha256 "$BACKUP_DIR" "$FINAL_BASENAME" "$CHECKSUM_FILE"

FILE_SIZE="$(du -h "$FINAL_FILE" | cut -f1)"
echo "==> Backup completed successfully!"
echo "    File:     ${FINAL_FILE} (${FILE_SIZE})"
echo "    Checksum: ${CHECKSUM_FILE}"

# Prune backups older than the newest BACKUP_RETENTION_COUNT
count=0
pruned=0
while IFS= read -r existing_file; do
    count=$((count + 1))
    if (( count > BACKUP_RETENTION_COUNT )); then
        rm -f "$existing_file" "${existing_file}.sha256"
        pruned=$((pruned + 1))
    fi
done < <(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name "${DB_NAME}_backup_*.dump.age" -o -name "${DB_NAME}_backup_*.dump" \) | sort -r)

if (( pruned > 0 )); then
    echo "    Pruned:   ${pruned} old backup(s) (retention: ${BACKUP_RETENTION_COUNT})"
fi
