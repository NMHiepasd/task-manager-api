#!/usr/bin/env bash
set -euo pipefail

BACKUP_ROOT="${BACKUP_ROOT:-/backups}"
BACKUP_MARKER_FILE="${BACKUP_MARKER_FILE:-${BACKUP_ROOT}/last_success}"
TMP_MARKER="${BACKUP_MARKER_FILE}.tmp"
BACKUP_AGE_RECIPIENT="${BACKUP_AGE_RECIPIENT:-}"
BACKUP_ALLOW_UNENCRYPTED="${BACKUP_ALLOW_UNENCRYPTED:-false}"

if [[ -z "$BACKUP_AGE_RECIPIENT" && "$BACKUP_ALLOW_UNENCRYPTED" != "true" ]]; then
    echo "Error: BACKUP_AGE_RECIPIENT must be set for encrypted backups (or set BACKUP_ALLOW_UNENCRYPTED=true to override)" >&2
    exit 1
fi

mkdir -p "${BACKUP_ROOT}/postgres" "${BACKUP_ROOT}/minio"

echo "==> [backup] Starting scheduled backup run at $(date -u +"%Y-%m-%dT%H:%M:%SZ")"
BACKUP_DIR="${BACKUP_ROOT}/postgres" BACKUP_REQUIRE_ENCRYPTION="true" /usr/local/bin/backup-db.sh
BACKUP_DIR="${BACKUP_ROOT}/minio" BACKUP_REQUIRE_ENCRYPTION="true" /usr/local/bin/backup-minio.sh

NOW_EPOCH="$(date +%s)"
echo "$NOW_EPOCH" > "$TMP_MARKER"
mv "$TMP_MARKER" "$BACKUP_MARKER_FILE"

METRICS_DIR="${BACKUP_METRICS_DIR:-/var/lib/backup-metrics}"
mkdir -p "$METRICS_DIR"
cat <<EOF > "${METRICS_DIR}/metrics.tmp"
# HELP backup_last_success_timestamp_seconds Unix timestamp of the last successful Postgres + MinIO backup.
# TYPE backup_last_success_timestamp_seconds gauge
backup_last_success_timestamp_seconds ${NOW_EPOCH}
EOF
mv "${METRICS_DIR}/metrics.tmp" "${METRICS_DIR}/metrics"

echo "==> [backup] Completed successfully; updated marker ${BACKUP_MARKER_FILE}"
