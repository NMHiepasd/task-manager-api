#!/usr/bin/env bash
set -euo pipefail

# Configuration from environment
BACKUP_DIR="${BACKUP_DIR:-./backups}"
BACKUP_FILE=""
PG_IMAGE="${PG_IMAGE:-postgres:16-alpine@sha256:81e77a4833487b8132fe4b00bedd39dc3f74b8641e387f19312a48f7de218c2e}"
DB_USER="${DB_USER:-postgres}"
DB_NAME="${DB_NAME:-task_manager}"
BACKUP_AGE_IDENTITY_FILE="${BACKUP_AGE_IDENTITY_FILE:-}"
DRILL_CONTAINER="task_manager_restore_drill_$$"
DECRYPTED_FILE=""
DRY_RUN=false

usage() {
    cat <<EOF
Usage: $(basename "$0") [--dry-run] [-h|--help] [path/to/backup.dump|.dump.age]

Run an automated PostgreSQL restore drill against a temporary container:
  1. Verify SHA-256 checksum (if <backup>.sha256 exists)
  2. Decrypt .age archive using BACKUP_AGE_IDENTITY_FILE (if encrypted)
  3. Start an ephemeral PostgreSQL 16 container
  4. Restore the dump using pg_restore and measure restore duration (RTO)
  5. Verify schema_migrations (not dirty), row counts, and foreign-key integrity
  6. Clean up the temporary container and print PASS or FAIL

Environment variables:
  BACKUP_DIR                Directory searched when no dump path argument is given (default: ./backups)
  BACKUP_AGE_IDENTITY_FILE  Path to age private identity file (required for .dump.age backups)
  PG_IMAGE                  PostgreSQL image for the temporary container
  DB_USER                   PostgreSQL user (default: postgres)
  DB_NAME                   PostgreSQL database (default: task_manager)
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
        -*)
            echo "Error: unknown argument '$1'" >&2
            usage >&2
            exit 2
            ;;
        *)
            BACKUP_FILE="$1"
            shift
            ;;
    esac
done

if [[ -z "$BACKUP_FILE" ]]; then
    if [[ -d "$BACKUP_DIR" ]]; then
        BACKUP_FILE="$(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name "*.dump.age" -o -name "*.dump" \) | sort -r | head -n 1 || true)"
    fi
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Image:      ${PG_IMAGE}"
    echo "[DRY-RUN] Dump file:  ${BACKUP_FILE:-<none found in ${BACKUP_DIR}>}"
    echo "[DRY-RUN] Encrypted:  $(if [[ "$BACKUP_FILE" == *.age ]]; then echo "yes (requires BACKUP_AGE_IDENTITY_FILE)"; else echo "no"; fi)"
    echo "[DRY-RUN] Container:  ${DRILL_CONTAINER} (ephemeral, auto-removed)"
    exit 0
fi

if [[ -z "$BACKUP_FILE" || ! -f "$BACKUP_FILE" ]]; then
    echo "RESULT: FAIL - no backup .dump or .dump.age file found (checked '${BACKUP_FILE:-$BACKUP_DIR}')" >&2
    exit 1
fi

cleanup() {
    docker rm -f "$DRILL_CONTAINER" >/dev/null 2>&1 || true
    if [[ -n "$DECRYPTED_FILE" && -f "$DECRYPTED_FILE" ]]; then
        rm -f "$DECRYPTED_FILE"
    fi
}
trap cleanup EXIT

DRILL_START="$(date +%s)"
DATE_UTC="$(date -u +"%Y-%m-%d %H:%M:%SZ")"
COMMIT_SHA="$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")"
DUMP_SIZE="$(du -h "$BACKUP_FILE" | cut -f1)"

echo "========================================================================"
echo "  TASK MANAGER API - POSTGRES RESTORE DRILL"
echo "  Date:      ${DATE_UTC}"
echo "  Commit:    ${COMMIT_SHA}"
echo "  Dump file: ${BACKUP_FILE} (${DUMP_SIZE})"
echo "========================================================================"

# 1. Verify SHA-256 checksum if present
CHECKSUM_FILE="${BACKUP_FILE}.sha256"
if [[ -f "$CHECKSUM_FILE" ]]; then
    echo -n "[1/4] Verifying SHA-256 checksum... "
    DUMP_DIR="$(dirname "$BACKUP_FILE")"
    CHECKSUM_NAME="$(basename "$CHECKSUM_FILE")"
    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$DUMP_DIR" && sha256sum -c "$CHECKSUM_NAME" >/dev/null)
    elif command -v shasum >/dev/null 2>&1; then
        (cd "$DUMP_DIR" && shasum -a 256 -c "$CHECKSUM_NAME" >/dev/null)
    else
        echo "FAILED (no sha256sum/shasum)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    echo "OK"
else
    echo "[1/4] Skipping checksum (no ${CHECKSUM_FILE} found)"
fi

# 1b. Decrypt .age archive if encrypted
RESTORE_SOURCE="$BACKUP_FILE"
DECRYPT_SECONDS=0
if [[ "$BACKUP_FILE" == *.age ]]; then
    echo -n "[1b/4] Decrypting .age backup... "
    if [[ -z "$BACKUP_AGE_IDENTITY_FILE" || ! -f "$BACKUP_AGE_IDENTITY_FILE" ]]; then
        echo "FAILED (BACKUP_AGE_IDENTITY_FILE is not set or file not found)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    if ! command -v age >/dev/null 2>&1; then
        echo "FAILED (age CLI not found in PATH)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    DECRYPT_START="$(date +%s)"
    DECRYPTED_FILE="$(mktemp "${TMPDIR:-/tmp}/restore_drill_XXXXXX.dump")"
    age -d -i "$BACKUP_AGE_IDENTITY_FILE" -o "$DECRYPTED_FILE" "$BACKUP_FILE"
    DECRYPT_END="$(date +%s)"
    DECRYPT_SECONDS=$((DECRYPT_END - DECRYPT_START))
    if [[ ! -s "$DECRYPTED_FILE" ]]; then
        echo "FAILED (decrypted dump is empty)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    RESTORE_SOURCE="$DECRYPTED_FILE"
    echo "OK (${DECRYPT_SECONDS}s)"
fi

# 2. Start temporary Postgres container
echo -n "[2/4] Starting temporary PostgreSQL container (${DRILL_CONTAINER})... "
docker run -d \
    --name "$DRILL_CONTAINER" \
    -e "POSTGRES_USER=${DB_USER}" \
    -e "POSTGRES_PASSWORD=drill_tmp_password" \
    -e "POSTGRES_DB=${DB_NAME}" \
    "$PG_IMAGE" >/dev/null

READY=false
for _ in $(seq 1 30); do
    if docker exec -e PGPASSWORD=drill_tmp_password "$DRILL_CONTAINER" pg_isready -h 127.0.0.1 -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1 \
        && docker exec -e PGPASSWORD=drill_tmp_password "$DRILL_CONTAINER" psql -h 127.0.0.1 -U "$DB_USER" -d "$DB_NAME" -c "SELECT 1" >/dev/null 2>&1; then
        READY=true
        break
    fi
    sleep 1
done

if [[ "$READY" != "true" ]]; then
    echo "FAILED (timeout waiting for pg_isready)" >&2
    echo "RESULT: FAIL"
    exit 1
fi
echo "OK"

# 3. Restore dump and measure RTO
echo -n "[3/4] Restoring dump with pg_restore... "
RESTORE_START="$(date +%s)"
docker exec -i -e PGPASSWORD=drill_tmp_password "$DRILL_CONTAINER" pg_restore \
    -h 127.0.0.1 \
    -U "$DB_USER" \
    -d "$DB_NAME" \
    --no-owner \
    --no-privileges \
    --exit-on-error < "$RESTORE_SOURCE"
RESTORE_END="$(date +%s)"
RESTORE_SECONDS=$((RESTORE_END - RESTORE_START))
echo "OK (${RESTORE_SECONDS}s)"

# 4. Run migration, row count, and referential integrity checks
echo "[4/4] Verifying schema_migrations, table counts, and foreign-key integrity..."
run_sql() {
    local sql="$1"
    docker exec -i -e PGPASSWORD=drill_tmp_password "$DRILL_CONTAINER" psql -h 127.0.0.1 -U "$DB_USER" -d "$DB_NAME" -t -A -c "$sql"
}

MIGRATION_ROW="$(run_sql "SELECT version || ':' || dirty FROM schema_migrations LIMIT 1;")"
MIGRATION_VERSION="${MIGRATION_ROW%%:*}"
MIGRATION_DIRTY="${MIGRATION_ROW##*:}"

if [[ -z "$MIGRATION_VERSION" || ( "$MIGRATION_DIRTY" != "f" && "$MIGRATION_DIRTY" != "false" ) ]]; then
    echo "FAILED: invalid schema_migrations state (version='${MIGRATION_VERSION}', dirty='${MIGRATION_DIRTY}')" >&2
    echo "RESULT: FAIL"
    exit 1
fi

COUNTS_SUMMARY="$(run_sql "
SELECT
  'users=' || (SELECT COUNT(*) FROM users) ||
  ', projects=' || (SELECT COUNT(*) FROM projects) ||
  ', tasks=' || (SELECT COUNT(*) FROM tasks) ||
  ', task_comments=' || (SELECT COUNT(*) FROM task_comments) ||
  ', task_attachments=' || (SELECT COUNT(*) FROM task_attachments) ||
  ', webhooks=' || (SELECT COUNT(*) FROM webhooks) ||
  ', outbox_events=' || (SELECT COUNT(*) FROM outbox_events);
")"

ORPHAN_COUNT="$(run_sql "
SELECT
  (SELECT COUNT(*) FROM tasks t LEFT JOIN users u ON t.creator_id = u.id WHERE u.id IS NULL) +
  (SELECT COUNT(*) FROM tasks t LEFT JOIN projects p ON t.project_id = p.id WHERE t.project_id IS NOT NULL AND p.id IS NULL) +
  (SELECT COUNT(*) FROM task_attachments a LEFT JOIN tasks t ON a.task_id = t.id WHERE t.id IS NULL);
")"

if [[ "$ORPHAN_COUNT" != "0" ]]; then
    echo "FAILED: detected ${ORPHAN_COUNT} orphaned foreign-key record(s)" >&2
    echo "RESULT: FAIL"
    exit 1
fi

DRILL_END="$(date +%s)"
TOTAL_SECONDS=$((DRILL_END - DRILL_START))

echo "    Migration version: ${MIGRATION_VERSION} (dirty=false)"
echo "    Row counts:        ${COUNTS_SUMMARY}"
echo "    FK integrity:      0 orphan records"
echo "    Decrypt time:      ${DECRYPT_SECONDS}s"
echo "    Restore time:      ${RESTORE_SECONDS}s (total drill: ${TOTAL_SECONDS}s)"
echo "========================================================================"
echo "RESULT: PASS (decrypt_seconds=${DECRYPT_SECONDS}s, restore_seconds=${RESTORE_SECONDS}s, dump_size=${DUMP_SIZE}, commit=${COMMIT_SHA})"
echo "========================================================================"
