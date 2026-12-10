#!/usr/bin/env bash
set -euo pipefail

BACKUP_ROOT="${BACKUP_ROOT:-/backups}"
RCLONE_CONFIG="${RCLONE_CONFIG:-/etc/rclone/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_CACHE_DIR="${RCLONE_CACHE_DIR:-/tmp/rclone-cache}"
BACKUP_METRICS_DIR="${BACKUP_METRICS_DIR:-/var/lib/offsite-metrics}"
BACKUP_OFFSITE_MARKER_FILE="${BACKUP_OFFSITE_MARKER_FILE:-${BACKUP_METRICS_DIR}/last_offsite_success}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

if [[ -z "$RCLONE_REMOTE" ]]; then
    echo "Error: RCLONE_REMOTE is required (e.g. offsite:task-manager-backups)" >&2
    exit 1
fi

verify_minio_encrypted_only() {
    local minio_dir="${BACKUP_ROOT}/minio"
    if [[ ! -d "$minio_dir" ]]; then
        return 0
    fi

    local unencrypted
    unencrypted="$(find "$minio_dir" -mindepth 1 \( -type d -o \( -type f ! -name '*.tar.gz.age' ! -name '*.tar.gz.age.sha256' \) \) | head -n 5)"
    if [[ -n "$unencrypted" ]]; then
        echo "Error: refusing to sync unencrypted MinIO artifacts in '${minio_dir}' (ADR-0027 requires *.tar.gz.age + .sha256):" >&2
        echo "$unencrypted" >&2
        return 1
    fi
}

verify_minio_encrypted_only

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Config:      ${RCLONE_CONFIG}"
    echo "[DRY-RUN] Postgres:    ${BACKUP_ROOT}/postgres/*.dump.age -> ${RCLONE_REMOTE}/postgres/"
    echo "[DRY-RUN] MinIO:       ${BACKUP_ROOT}/minio/*.tar.gz.age -> ${RCLONE_REMOTE}/minio/"
    echo "[DRY-RUN] Marker:      ${BACKUP_OFFSITE_MARKER_FILE}"
    echo "[DRY-RUN] Metrics:     ${BACKUP_METRICS_DIR}/metrics"
    exit 0
fi

if [[ ! -f "$RCLONE_CONFIG" ]]; then
    echo "Error: rclone config file not found at '${RCLONE_CONFIG}'" >&2
    exit 1
fi

mkdir -p "$RCLONE_CACHE_DIR" "$BACKUP_METRICS_DIR"

echo "==> [offsite-sync] Starting rclone copy to '${RCLONE_REMOTE}' at $(date -u +"%Y-%m-%dT%H:%M:%SZ")"

if [[ -d "${BACKUP_ROOT}/postgres" ]]; then
    rclone copy "${BACKUP_ROOT}/postgres" "${RCLONE_REMOTE}/postgres" \
        --config "$RCLONE_CONFIG" \
        --cache-dir "$RCLONE_CACHE_DIR" \
        --filter "+ *.dump.age" \
        --filter "+ *.dump.age.sha256" \
        --filter "- *" \
        --transfers 2 \
        --checkers 4
fi

if [[ -d "${BACKUP_ROOT}/minio" ]]; then
    rclone copy "${BACKUP_ROOT}/minio" "${RCLONE_REMOTE}/minio" \
        --config "$RCLONE_CONFIG" \
        --cache-dir "$RCLONE_CACHE_DIR" \
        --filter "+ *.tar.gz.age" \
        --filter "+ *.tar.gz.age.sha256" \
        --filter "- *" \
        --transfers 4 \
        --checkers 8
fi

NOW_EPOCH="$(date +%s)"
TMP_MARKER="${BACKUP_OFFSITE_MARKER_FILE}.tmp"
echo "$NOW_EPOCH" > "$TMP_MARKER"
mv "$TMP_MARKER" "$BACKUP_OFFSITE_MARKER_FILE"

cat <<EOF > "${BACKUP_METRICS_DIR}/metrics.tmp"
# HELP backup_last_offsite_success_timestamp_seconds Unix timestamp of the last successful off-site backup sync.
# TYPE backup_last_offsite_success_timestamp_seconds gauge
backup_last_offsite_success_timestamp_seconds ${NOW_EPOCH}
EOF
mv "${BACKUP_METRICS_DIR}/metrics.tmp" "${BACKUP_METRICS_DIR}/metrics"

echo "==> [offsite-sync] Completed successfully; updated marker ${BACKUP_OFFSITE_MARKER_FILE}"
