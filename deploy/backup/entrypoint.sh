#!/usr/bin/env bash
set -euo pipefail

BACKUP_CRON="${BACKUP_CRON:-0 2 * * *}"
BACKUP_RUN_ON_STARTUP="${BACKUP_RUN_ON_STARTUP:-true}"

echo "${BACKUP_CRON} /usr/local/bin/run-backup.sh >> /proc/1/fd/1 2>> /proc/1/fd/2" > /etc/crontabs/root

if [[ "$BACKUP_RUN_ON_STARTUP" == "true" ]]; then
    /usr/local/bin/run-backup.sh || echo "==> [backup] Initial backup failed; crond will retry on schedule" >&2
fi

echo "==> [backup] Starting metrics endpoint on :9105"
httpd -p 9105 -h /var/lib/backup-metrics

echo "==> [backup] Starting crond with schedule: ${BACKUP_CRON}"
exec crond -f -l 2
