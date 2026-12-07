#!/usr/bin/env bash
set -euo pipefail

BACKUP_ROOT="${BACKUP_ROOT:-/backups}"
RCLONE_CONFIG="${RCLONE_CONFIG:-/etc/rclone/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_CACHE_DIR="${RCLONE_CACHE_DIR:-/tmp/rclone-cache}"
BACKUP_METRICS_DIR="${BACKUP_METRICS_DIR:-/var/lib/backup-metrics}"
BACKUP_OFFSITE_MARKER_FILE="${BACKUP_OFFSITE_MARKER_FILE:-${BACKUP_METRICS_DIR}/last_offsite_success}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

if [[ -z "$RCLONE_REMOTE" ]]; then
    echo "Error: RCLONE_REMOTE is required (e.g. offsite:task-manager-backups)" >&2
    exit 1
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Config:      ${RCLONE_CONFIG}"
    echo "[DRY-RUN] Postgres:    ${BACKUP_ROOT}/postgres/*.dump.age -> ${RCLONE_REMOTE}/postgres/"
    echo "[DRY-RUN] MinIO:       ${BACKUP_ROOT}/minio -> ${RCLONE_REMOTE}/minio/"
    echo "[DRY-RUN] Marker:      ${BACKUP_OFFSITE_MARKER_FILE}"
    echo "[DRY-RUN] Metrics:     ${BACKUP_METRICS_DIR}/offsite"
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
        --include "*.dump.age" \
        --include "*.dump.age.sha256" \
        --transfers 2 \
        --checkers 4
fi

if [[ -d "${BACKUP_ROOT}/minio" ]]; then
    rclone copy "${BACKUP_ROOT}/minio" "${RCLONE_REMOTE}/minio" \
        --config "$RCLONE_CONFIG" \
        --cache-dir "$RCLONE_CACHE_DIR" \
        --transfers 4 \
        --checkers 8
fi

NOW_EPOCH="$(date +%s)"
TMP_MARKER="${BACKUP_OFFSITE_MARKER_FILE}.tmp"
echo "$NOW_EPOCH" > "$TMP_MARKER"
mv "$TMP_MARKER" "$BACKUP_OFFSITE_MARKER_FILE"

cat <<EOF > "${BACKUP_METRICS_DIR}/offsite.tmp"
# HELP backup_last_offsite_success_timestamp_seconds Unix timestamp of the last successful off-site backup sync.
# TYPE backup_last_offsite_success_timestamp_seconds gauge
backup_last_offsite_success_timestamp_seconds ${NOW_EPOCH}
EOF
mv "${BACKUP_METRICS_DIR}/offsite.tmp" "${BACKUP_METRICS_DIR}/offsite"

echo "==> [offsite-sync] Completed successfully; updated marker ${BACKUP_OFFSITE_MARKER_FILE}"
