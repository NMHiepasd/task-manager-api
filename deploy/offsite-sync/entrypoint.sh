#!/usr/bin/env bash
set -euo pipefail

RCLONE_CONFIG="${RCLONE_CONFIG:-/etc/rclone/rclone.conf}"
BACKUP_OFFSITE_CRON="${BACKUP_OFFSITE_CRON:-30 2 * * *}"
BACKUP_OFFSITE_PRUNE_CRON="${BACKUP_OFFSITE_PRUNE_CRON:-0 4 * * 0}"
BACKUP_OFFSITE_RUN_ON_STARTUP="${BACKUP_OFFSITE_RUN_ON_STARTUP:-true}"
CRON_DIR="/tmp/crontabs"

if [[ -d "$RCLONE_CONFIG" ]]; then
    echo "ERROR: '${RCLONE_CONFIG}' is a directory, not a file. Remove the empty directory on the host and create deploy/offsite-sync/secrets/rclone.conf from deploy/offsite-sync/secrets/rclone.conf.example." >&2
    exit 1
fi

if [[ ! -f "$RCLONE_CONFIG" || ! -s "$RCLONE_CONFIG" ]]; then
    echo "ERROR: rclone config file not found or empty at '${RCLONE_CONFIG}'. Create deploy/offsite-sync/secrets/rclone.conf from deploy/offsite-sync/secrets/rclone.conf.example before starting offsite-sync." >&2
    exit 1
fi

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
