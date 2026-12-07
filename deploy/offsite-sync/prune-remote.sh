#!/usr/bin/env bash
set -euo pipefail

# Separate, intentional remote retention pruning script.
# Prefer remote bucket Object Lock / Lifecycle rules; set BACKUP_REMOTE_RETENTION_DAYS=0 to disable pruning.
RCLONE_CONFIG="${RCLONE_CONFIG:-/etc/rclone/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_CACHE_DIR="${RCLONE_CACHE_DIR:-/tmp/rclone-cache}"
BACKUP_REMOTE_RETENTION_DAYS="${BACKUP_REMOTE_RETENTION_DAYS:-30}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

if ! [[ "$BACKUP_REMOTE_RETENTION_DAYS" =~ ^[0-9]+$ ]]; then
    echo "Error: BACKUP_REMOTE_RETENTION_DAYS must be a non-negative integer" >&2
    exit 1
fi

if (( BACKUP_REMOTE_RETENTION_DAYS == 0 )); then
    echo "==> [offsite-prune] Remote pruning disabled (BACKUP_REMOTE_RETENTION_DAYS=0)"
    exit 0
fi

if [[ -z "$RCLONE_REMOTE" ]]; then
    echo "Error: RCLONE_REMOTE is required" >&2
    exit 1
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Would run: rclone delete '${RCLONE_REMOTE}' --min-age ${BACKUP_REMOTE_RETENTION_DAYS}d"
    exit 0
fi

if [[ ! -f "$RCLONE_CONFIG" ]]; then
    echo "Error: rclone config file not found at '${RCLONE_CONFIG}'" >&2
    exit 1
fi

mkdir -p "$RCLONE_CACHE_DIR"

echo "==> [offsite-prune] Pruning remote objects older than ${BACKUP_REMOTE_RETENTION_DAYS}d in '${RCLONE_REMOTE}'..."
rclone delete "$RCLONE_REMOTE" \
    --config "$RCLONE_CONFIG" \
    --cache-dir "$RCLONE_CACHE_DIR" \
    --min-age "${BACKUP_REMOTE_RETENTION_DAYS}d"

rclone rmdirs "$RCLONE_REMOTE" \
    --config "$RCLONE_CONFIG" \
    --cache-dir "$RCLONE_CACHE_DIR" \
    --leave-root || true

echo "==> [offsite-prune] Completed remote retention pruning"
