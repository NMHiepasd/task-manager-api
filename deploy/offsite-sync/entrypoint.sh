#!/usr/bin/env bash
set -euo pipefail

BACKUP_OFFSITE_CRON="${BACKUP_OFFSITE_CRON:-30 2 * * *}"
BACKUP_OFFSITE_PRUNE_CRON="${BACKUP_OFFSITE_PRUNE_CRON:-0 4 * * 0}"
BACKUP_OFFSITE_RUN_ON_STARTUP="${BACKUP_OFFSITE_RUN_ON_STARTUP:-true}"
CRON_DIR="/tmp/crontabs"

mkdir -p "$CRON_DIR"
cat <<EOF > "${CRON_DIR}/root"
${BACKUP_OFFSITE_CRON} /usr/local/bin/sync.sh >> /proc/1/fd/1 2>> /proc/1/fd/2
${BACKUP_OFFSITE_PRUNE_CRON} /usr/local/bin/prune-remote.sh >> /proc/1/fd/1 2>> /proc/1/fd/2
EOF

if [[ "$BACKUP_OFFSITE_RUN_ON_STARTUP" == "true" ]]; then
    /usr/local/bin/sync.sh || echo "==> [offsite-sync] Initial sync failed; crond will retry on schedule" >&2
fi

echo "==> [offsite-sync] Starting crond (sync: '${BACKUP_OFFSITE_CRON}', prune: '${BACKUP_OFFSITE_PRUNE_CRON}')"
exec crond -f -l 2 -c "$CRON_DIR"
