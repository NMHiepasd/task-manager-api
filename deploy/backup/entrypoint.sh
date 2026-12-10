#!/usr/bin/env bash
set -euo pipefail

BACKUP_CRON="${BACKUP_CRON:-0 2 * * *}"
BACKUP_RUN_ON_STARTUP="${BACKUP_RUN_ON_STARTUP:-true}"
CRON_DIR="/tmp/crontabs"

mkdir -p "$CRON_DIR"
echo "${BACKUP_CRON} /usr/local/bin/run-backup.sh >> /proc/1/fd/1 2>> /proc/1/fd/2" > "${CRON_DIR}/root"

if [[ "$BACKUP_RUN_ON_STARTUP" == "true" ]]; then
    /usr/local/bin/run-backup.sh || echo "==> [backup] Initial backup failed; crond will retry on schedule" >&2
fi

echo "==> [backup] Starting metrics endpoints on :9105 (backup) and :9106 (offsite)"
httpd -p 9105 -h /var/lib/backup-metrics
httpd -p 9106 -h /var/lib/offsite-metrics

echo "==> [backup] Starting crond with schedule: ${BACKUP_CRON}"
exec crond -f -l 2 -c "$CRON_DIR"
