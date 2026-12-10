#!/usr/bin/env bash
set -euo pipefail

# Configuration from environment
RCLONE_CONFIG="${RCLONE_CONFIG:-./deploy/offsite-sync/secrets/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_IMAGE="${RCLONE_IMAGE:-rclone/rclone:1.69.1}"
BACKUP_AGE_IDENTITY_FILE="${BACKUP_AGE_IDENTITY_FILE:-}"
BACKUP_ALLOW_MISSING_CHECKSUM="${BACKUP_ALLOW_MISSING_CHECKSUM:-false}"
KEEP_FILES=false
DRY_RUN=false

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK_DIR=""

usage() {
    cat <<EOF
Usage: $(basename "$0") [--remote <remote:path>] [--keep-files] [--dry-run] [-h|--help]

One-step off-site PostgreSQL restore drill (for MinIO off-site restore, see restore-minio-drill.sh):
  1. Locate the newest encrypted (.dump.age) or plaintext (.dump) backup in RCLONE_REMOTE/postgres
  2. Download the backup and its .sha256 checksum via rclone (local binary or Docker fallback)
  3. Run scripts/restore-drill.sh (verify SHA-256, decrypt with age, pg_restore, integrity checks)
  4. Print download + decrypt + restore timing summary (RTO)

Environment variables:
  RCLONE_REMOTE             Remote target path (e.g. offsite:task-manager-backups)
  RCLONE_CONFIG             Path to rclone.conf (default: ./deploy/offsite-sync/secrets/rclone.conf)
  RCLONE_IMAGE              Docker image used when rclone is not installed locally
  BACKUP_AGE_IDENTITY_FILE  Path to age private identity file (required for .dump.age backups)
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --remote)
            RCLONE_REMOTE="${2:-}"
            shift 2
            ;;
        --keep-files)
            KEEP_FILES=true
            shift
            ;;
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

if [[ -z "$RCLONE_REMOTE" ]]; then
    echo "Error: RCLONE_REMOTE is required (pass --remote or set RCLONE_REMOTE)" >&2
    exit 1
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Remote:        ${RCLONE_REMOTE}/postgres/"
    echo "[DRY-RUN] rclone.conf:   ${RCLONE_CONFIG}"
    echo "[DRY-RUN] Identity file: ${BACKUP_AGE_IDENTITY_FILE:-<unset>}"
    echo "[DRY-RUN] Drill script:  ${SCRIPT_DIR}/restore-drill.sh"
    exit 0
fi

if [[ ! -f "$RCLONE_CONFIG" ]]; then
    echo "Error: rclone config file not found at '${RCLONE_CONFIG}'" >&2
    exit 1
fi

ABS_RCLONE_CONFIG="$(cd "$(dirname "$RCLONE_CONFIG")" && pwd)/$(basename "$RCLONE_CONFIG")"
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/offsite_restore_XXXXXX")"

cleanup() {
    if [[ "$KEEP_FILES" != "true" && -n "$WORK_DIR" && -d "$WORK_DIR" ]]; then
        rm -rf "$WORK_DIR"
    fi
}
trap cleanup EXIT

run_rclone() {
    if command -v rclone >/dev/null 2>&1; then
        rclone --config "$ABS_RCLONE_CONFIG" "$@"
    else
        local host_config="$ABS_RCLONE_CONFIG"
        local host_work="$WORK_DIR"
        if command -v cygpath >/dev/null 2>&1; then
            host_config="$(cygpath -w "$ABS_RCLONE_CONFIG")"
            host_work="$(cygpath -w "$WORK_DIR")"
        fi
        MSYS_NO_PATHCONV=1 docker run --rm \
            -v "${host_config}:/config/rclone/rclone.conf:ro" \
            -v "${host_work}:/work" \
            "$RCLONE_IMAGE" "$@"
    fi
}

echo "==> [1/3] Listing remote backups in '${RCLONE_REMOTE}/postgres/'..."
LATEST_REMOTE_FILE="$(
    run_rclone lsf "${RCLONE_REMOTE}/postgres" --files-only \
        | grep -E '\.dump(\.age)?$' \
        | sort -r \
        | head -n 1 \
        | tr -d '\r' || true
)"

if [[ -z "$LATEST_REMOTE_FILE" ]]; then
    echo "RESULT: FAIL - no .dump or .dump.age backup found in '${RCLONE_REMOTE}/postgres'" >&2
    exit 1
fi

echo "    Found newest backup: ${LATEST_REMOTE_FILE}"

echo "==> [2/3] Downloading backup and checksum from off-site remote..."
DOWNLOAD_START="$(date +%s)"
if command -v rclone >/dev/null 2>&1; then
    run_rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST_REMOTE_FILE}" "${WORK_DIR}/${LATEST_REMOTE_FILE}"
    if ! run_rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST_REMOTE_FILE}.sha256" "${WORK_DIR}/${LATEST_REMOTE_FILE}.sha256" 2>/dev/null; then
        if [[ "$BACKUP_ALLOW_MISSING_CHECKSUM" != "true" ]]; then
            echo "RESULT: FAIL - failed to download checksum '${LATEST_REMOTE_FILE}.sha256'" >&2
            exit 1
        fi
    fi
else
    run_rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST_REMOTE_FILE}" "/work/${LATEST_REMOTE_FILE}"
    if ! run_rclone copyto "${RCLONE_REMOTE}/postgres/${LATEST_REMOTE_FILE}.sha256" "/work/${LATEST_REMOTE_FILE}.sha256" 2>/dev/null; then
        if [[ "$BACKUP_ALLOW_MISSING_CHECKSUM" != "true" ]]; then
            echo "RESULT: FAIL - failed to download checksum '${LATEST_REMOTE_FILE}.sha256'" >&2
            exit 1
        fi
    fi
fi
DOWNLOAD_END="$(date +%s)"
DOWNLOAD_SECONDS=$((DOWNLOAD_END - DOWNLOAD_START))

if [[ ! -s "${WORK_DIR}/${LATEST_REMOTE_FILE}" ]]; then
    echo "RESULT: FAIL - downloaded file '${WORK_DIR}/${LATEST_REMOTE_FILE}' is empty or missing" >&2
    exit 1
fi

DUMP_SIZE="$(du -h "${WORK_DIR}/${LATEST_REMOTE_FILE}" | cut -f1)"
echo "    Downloaded ${LATEST_REMOTE_FILE} (${DUMP_SIZE}) in ${DOWNLOAD_SECONDS}s"

echo "==> [3/3] Running restore-drill.sh..."
BACKUP_AGE_IDENTITY_FILE="$BACKUP_AGE_IDENTITY_FILE" "${SCRIPT_DIR}/restore-drill.sh" "${WORK_DIR}/${LATEST_REMOTE_FILE}"

echo "Off-site download time: ${DOWNLOAD_SECONDS}s (file=${LATEST_REMOTE_FILE}, size=${DUMP_SIZE})"
if [[ "$KEEP_FILES" == "true" ]]; then
    echo "Downloaded files kept in: ${WORK_DIR}"
fi
