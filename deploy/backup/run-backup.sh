#!/usr/bin/env bash
set -euo pipefail

BACKUP_ROOT="${BACKUP_ROOT:-/backups}"
BACKUP_MARKER_FILE="${BACKUP_MARKER_FILE:-${BACKUP_ROOT}/last_success}"
TMP_MARKER="${BACKUP_MARKER_FILE}.tmp"

mkdir -p "${BACKUP_ROOT}/postgres" "${BACKUP_ROOT}/minio"

echo "==> [backup] Starting scheduled backup run at $(date -u +"%Y-%m-%dT%H:%M:%SZ")"
BACKUP_DIR="${BACKUP_ROOT}/postgres" /usr/local/bin/backup-db.sh
BACKUP_DIR="${BACKUP_ROOT}/minio" /usr/local/bin/backup-minio.sh

date +%s > "$TMP_MARKER"
mv "$TMP_MARKER" "$BACKUP_MARKER_FILE"
echo "==> [backup] Completed successfully; updated marker ${BACKUP_MARKER_FILE}"
