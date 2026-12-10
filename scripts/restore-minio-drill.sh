#!/usr/bin/env bash
set -euo pipefail

# Automated MinIO off-site restore drill (ADR-0027):
#   1. Locate and download the newest encrypted (.tar.gz.age) or .tar.gz archive + .sha256 from RCLONE_REMOTE/minio/
#   2. Verify SHA-256 checksum, decrypt with age (using BACKUP_AGE_IDENTITY_FILE), and extract tar.gz
#   3. Start an ephemeral MinIO container and mirror objects into a temporary bucket
#   4. Verify object count and sample SHA-256 checksum match
RCLONE_CONFIG="${RCLONE_CONFIG:-./deploy/offsite-sync/secrets/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_IMAGE="${RCLONE_IMAGE:-rclone/rclone:1.69.1}"
MINIO_IMAGE="${MINIO_IMAGE:-cgr.dev/chainguard/minio:latest@sha256:59953701f8f8d0de81aab456f0b0b6c0a1804119415559bf7ede79d944108879}"
BACKUP_AGE_IDENTITY_FILE="${BACKUP_AGE_IDENTITY_FILE:-}"
BACKUP_ALLOW_MISSING_CHECKSUM="${BACKUP_ALLOW_MISSING_CHECKSUM:-false}"
DRILL_CONTAINER="task_manager_minio_drill_$$"
TEMP_BUCKET="drill-restore-$$"
DRY_RUN=false
WORK_DIR=""

usage() {
    cat <<EOF
Usage: $(basename "$0") [--remote <remote:path>] [--dry-run] [-h|--help]

Run an automated MinIO off-site restore drill against an ephemeral MinIO container:
  1. Download the newest .tar.gz.age (or .tar.gz) archive + .sha256 under RCLONE_REMOTE/minio/
  2. Verify SHA-256 checksum, decrypt with age, and extract archive
  3. Start an ephemeral MinIO container and mirror objects to a temporary bucket
  4. Compare total object count and verify SHA-256 checksum on a sample object
  5. Clean up container and temp files, then print PASS or FAIL

Environment variables:
  RCLONE_REMOTE             Remote target path (e.g. localminio:task-manager-backups)
  RCLONE_CONFIG             Path to rclone.conf (default: ./deploy/offsite-sync/secrets/rclone.conf)
  RCLONE_IMAGE              Docker image used when rclone is not installed locally
  BACKUP_AGE_IDENTITY_FILE  Path to age private identity file (required for .tar.gz.age archives)
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --remote)
            RCLONE_REMOTE="${2:-}"
            shift 2
            ;;
        --dry-run)
            DRY_RUN=true
            shift
            ;;
        --allow-missing-checksum)
            BACKUP_ALLOW_MISSING_CHECKSUM=true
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
    echo "[DRY-RUN] Remote:        ${RCLONE_REMOTE}/minio/"
    echo "[DRY-RUN] rclone.conf:   ${RCLONE_CONFIG}"
    echo "[DRY-RUN] Identity file: ${BACKUP_AGE_IDENTITY_FILE:-<unset>}"
    echo "[DRY-RUN] MinIO image:   ${MINIO_IMAGE}"
    echo "[DRY-RUN] Bucket:        ${TEMP_BUCKET}"
    exit 0
fi

if [[ ! -f "$RCLONE_CONFIG" ]]; then
    echo "Error: rclone config file not found at '${RCLONE_CONFIG}'" >&2
    exit 1
fi

ABS_RCLONE_CONFIG="$(cd "$(dirname "$RCLONE_CONFIG")" && pwd)/$(basename "$RCLONE_CONFIG")"
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/minio_drill_XXXXXX")"

cleanup() {
    docker rm -f "$DRILL_CONTAINER" >/dev/null 2>&1 || true
    if [[ -n "$WORK_DIR" && -d "$WORK_DIR" ]]; then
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

verify_sha256() {
    local dir="$1"
    local checksum_file="$2"
    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$dir" && sha256sum -c "$checksum_file" >/dev/null)
    elif command -v shasum >/dev/null 2>&1; then
        (cd "$dir" && shasum -a 256 -c "$checksum_file" >/dev/null)
    else
        echo "Error: neither sha256sum nor shasum is available" >&2
        return 1
    fi
}

sha256_stdin() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 | awk '{print $1}'
    else
        echo "Error: neither sha256sum nor shasum is available" >&2
        return 1
    fi
}

echo "========================================================================"
echo "  TASK MANAGER API - MINIO OFF-SITE RESTORE DRILL"
echo "  Date:   $(date -u +"%Y-%m-%d %H:%M:%SZ")"
echo "  Commit: $(git rev-parse --short HEAD 2>/dev/null || echo "unknown")"
echo "========================================================================"

echo -n "[1/5] Finding newest MinIO archive in '${RCLONE_REMOTE}/minio/'... "
LATEST_ARCHIVE="$(
    run_rclone lsf "${RCLONE_REMOTE}/minio" --files-only \
        | grep -E '\.tar\.gz(\.age)?$' \
        | sort -r \
        | head -n 1 \
        | tr -d '\r' || true
)"
if [[ -z "$LATEST_ARCHIVE" ]]; then
    echo "FAILED (no .tar.gz or .tar.gz.age archive found)" >&2
    echo "RESULT: FAIL"
    exit 1
fi
echo "OK (${LATEST_ARCHIVE})"

echo -n "[2/5] Downloading archive and checksum from off-site remote... "
DOWNLOAD_START="$(date +%s)"
if command -v rclone >/dev/null 2>&1; then
    run_rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_ARCHIVE}" "${WORK_DIR}/${LATEST_ARCHIVE}"
    if ! run_rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_ARCHIVE}.sha256" "${WORK_DIR}/${LATEST_ARCHIVE}.sha256" 2>/dev/null; then
        if [[ "$BACKUP_ALLOW_MISSING_CHECKSUM" != "true" ]]; then
            echo "FAILED (checksum .sha256 missing or failed to download)" >&2
            echo "RESULT: FAIL"
            exit 1
        fi
    fi
else
    run_rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_ARCHIVE}" "/work/${LATEST_ARCHIVE}"
    if ! run_rclone copyto "${RCLONE_REMOTE}/minio/${LATEST_ARCHIVE}.sha256" "/work/${LATEST_ARCHIVE}.sha256" 2>/dev/null; then
        if [[ "$BACKUP_ALLOW_MISSING_CHECKSUM" != "true" ]]; then
            echo "FAILED (checksum .sha256 missing or failed to download)" >&2
            echo "RESULT: FAIL"
            exit 1
        fi
    fi
fi
DOWNLOAD_END="$(date +%s)"
DOWNLOAD_SECONDS=$((DOWNLOAD_END - DOWNLOAD_START))

if [[ ! -s "${WORK_DIR}/${LATEST_ARCHIVE}" ]]; then
    echo "FAILED (downloaded archive is missing or empty)" >&2
    echo "RESULT: FAIL"
    exit 1
fi
ARCHIVE_SIZE="$(du -sh "${WORK_DIR}/${LATEST_ARCHIVE}" | cut -f1)"
echo "OK (${ARCHIVE_SIZE}, ${DOWNLOAD_SECONDS}s)"

echo -n "[3/5] Verifying checksum, decrypting, and extracting archive... "
DECRYPT_START="$(date +%s)"
if [[ -f "${WORK_DIR}/${LATEST_ARCHIVE}.sha256" ]]; then
    if ! verify_sha256 "$WORK_DIR" "${LATEST_ARCHIVE}.sha256"; then
        echo "FAILED (SHA-256 mismatch)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
elif [[ "$BACKUP_ALLOW_MISSING_CHECKSUM" != "true" ]]; then
    echo "FAILED (missing .sha256 checksum file)" >&2
    echo "RESULT: FAIL"
    exit 1
fi

mkdir -p "${WORK_DIR}/snapshot"
if [[ "$LATEST_ARCHIVE" == *.age ]]; then
    if [[ -z "$BACKUP_AGE_IDENTITY_FILE" || ! -f "$BACKUP_AGE_IDENTITY_FILE" ]]; then
        echo "FAILED (BACKUP_AGE_IDENTITY_FILE is required to decrypt ${LATEST_ARCHIVE})" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    if ! command -v age >/dev/null 2>&1; then
        echo "FAILED (age CLI not found in PATH)" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    age -d -i "$BACKUP_AGE_IDENTITY_FILE" "${WORK_DIR}/${LATEST_ARCHIVE}" | tar -xzf - -C "${WORK_DIR}/snapshot"
else
    tar -xzf "${WORK_DIR}/${LATEST_ARCHIVE}" -C "${WORK_DIR}/snapshot"
fi
DECRYPT_END="$(date +%s)"
DECRYPT_SECONDS=$((DECRYPT_END - DECRYPT_START))
SNAPSHOT_SIZE="$(du -sh "${WORK_DIR}/snapshot" | cut -f1)"
LOCAL_COUNT="$(find "${WORK_DIR}/snapshot" -type f | wc -l | tr -d ' ')"
echo "OK (${LOCAL_COUNT} objects, archive=${ARCHIVE_SIZE}, extracted=${SNAPSHOT_SIZE}, ${DECRYPT_SECONDS}s)"

echo -n "[4/5] Starting ephemeral MinIO & mirroring to '${TEMP_BUCKET}'... "
HOST_SNAPSHOT="${WORK_DIR}/snapshot"
if command -v cygpath >/dev/null 2>&1; then
    HOST_SNAPSHOT="$(cygpath -w "$HOST_SNAPSHOT")"
fi
MSYS_NO_PATHCONV=1 docker run -d \
    --name "$DRILL_CONTAINER" \
    -e MINIO_ROOT_USER=drilladmin \
    -e MINIO_ROOT_PASSWORD=drillpassword123 \
    -v "${HOST_SNAPSHOT}:/restore:ro" \
    "$MINIO_IMAGE" server /data >/dev/null

READY=false
for _ in $(seq 1 20); do
    if docker exec "$DRILL_CONTAINER" mc ready local >/dev/null 2>&1; then
        READY=true
        break
    fi
    sleep 1
done
if [[ "$READY" != "true" ]]; then
    echo "FAILED (MinIO container not ready)" >&2
    echo "RESULT: FAIL"
    exit 1
fi

RESTORE_START="$(date +%s)"
docker exec "$DRILL_CONTAINER" sh -c "
    mc alias set drill http://127.0.0.1:9000 drilladmin drillpassword123 >/dev/null &&
    mc mb --ignore-existing drill/${TEMP_BUCKET} >/dev/null &&
    mc mirror --overwrite /restore drill/${TEMP_BUCKET} >/dev/null
"
RESTORE_END="$(date +%s)"
RESTORE_SECONDS=$((RESTORE_END - RESTORE_START))
echo "OK (${RESTORE_SECONDS}s)"

echo -n "[5/5] Verifying object count and sample SHA-256 checksum... "
RESTORED_COUNT="$(docker exec "$DRILL_CONTAINER" sh -c "mc ls --recursive drill/${TEMP_BUCKET} | wc -l" | tr -d ' \r')"
if [[ "$LOCAL_COUNT" != "$RESTORED_COUNT" ]]; then
    echo "FAILED (expected ${LOCAL_COUNT} objects, got ${RESTORED_COUNT})" >&2
    echo "RESULT: FAIL"
    exit 1
fi

SAMPLE_STATUS="skipped (0 objects)"
if (( LOCAL_COUNT > 0 )); then
    SAMPLE_FILE="$(cd "${WORK_DIR}/snapshot" && find . -type f | head -n 1 | sed 's|^\./||')"
    LOCAL_HASH="$(sha256_stdin < "${WORK_DIR}/snapshot/${SAMPLE_FILE}")"
    RESTORED_HASH="$(docker exec "$DRILL_CONTAINER" mc cat "drill/${TEMP_BUCKET}/${SAMPLE_FILE}" | sha256_stdin)"
    if [[ "$LOCAL_HASH" != "$RESTORED_HASH" ]]; then
        echo "FAILED (checksum mismatch for '${SAMPLE_FILE}': ${LOCAL_HASH} != ${RESTORED_HASH})" >&2
        echo "RESULT: FAIL"
        exit 1
    fi
    SAMPLE_STATUS="match (${SAMPLE_FILE})"
fi
echo "OK (objects=${RESTORED_COUNT}, sample=${SAMPLE_STATUS})"

echo "========================================================================"
echo "RESULT: PASS (archive=${LATEST_ARCHIVE}, objects=${RESTORED_COUNT}, archive_size=${ARCHIVE_SIZE}, extracted_size=${SNAPSHOT_SIZE}, download_seconds=${DOWNLOAD_SECONDS}s, decrypt_seconds=${DECRYPT_SECONDS}s, restore_seconds=${RESTORE_SECONDS}s)"
echo "========================================================================"
