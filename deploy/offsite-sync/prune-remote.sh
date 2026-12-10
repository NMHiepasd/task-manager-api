#!/usr/bin/env bash
set -euo pipefail

# Separate, intentional remote retention pruning script.
# Prunes expired backup artifacts by parsing the UTC timestamp in the snapshot filename
# (*_backup_YYYYMMDD_HHMMSSZ.*) rather than object modtime, preventing partial deletion
# of files belonging to newer snapshots (ADR-0027).
# Set BACKUP_REMOTE_RETENTION_DAYS=0 to disable pruning.
RCLONE_CONFIG="${RCLONE_CONFIG:-/etc/rclone/rclone.conf}"
RCLONE_REMOTE="${RCLONE_REMOTE:-}"
RCLONE_CACHE_DIR="${RCLONE_CACHE_DIR:-/tmp/rclone-cache}"
BACKUP_REMOTE_RETENTION_DAYS="${BACKUP_REMOTE_RETENTION_DAYS:-30}"
RCLONE_TEST_LIST_FILE="${RCLONE_TEST_LIST_FILE:-}"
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

NOW_EPOCH="$(date -u +%s)"
CUTOFF_EPOCH="$(( NOW_EPOCH - BACKUP_REMOTE_RETENTION_DAYS * 86400 ))"
CUTOFF_TS="$(date -u -d "@${CUTOFF_EPOCH}" +"%Y%m%d%H%M%S" 2>/dev/null || date -u -r "${CUTOFF_EPOCH}" +"%Y%m%d%H%M%S")"

list_remote_files() {
    if [[ -n "$RCLONE_TEST_LIST_FILE" ]]; then
        cat "$RCLONE_TEST_LIST_FILE"
        return 0
    fi
    rclone lsf "$RCLONE_REMOTE" \
        --config "$RCLONE_CONFIG" \
        --cache-dir "$RCLONE_CACHE_DIR" \
        --recursive \
        --files-only
}

if [[ "$DRY_RUN" != "true" && ! -f "$RCLONE_CONFIG" ]]; then
    echo "Error: rclone config file not found at '${RCLONE_CONFIG}'" >&2
    exit 1
fi

if [[ "$DRY_RUN" != "true" ]]; then
    mkdir -p "$RCLONE_CACHE_DIR"
elif [[ -z "$RCLONE_TEST_LIST_FILE" && ! -f "$RCLONE_CONFIG" ]]; then
    echo "[DRY-RUN] Cutoff timestamp (UTC): ${CUTOFF_TS} (retention: ${BACKUP_REMOTE_RETENTION_DAYS}d)"
    echo "[DRY-RUN] Would list '${RCLONE_REMOTE}' via rclone lsf and delete snapshot files older than ${CUTOFF_TS}"
    exit 0
fi

echo "==> [offsite-prune] Pruning remote snapshots older than ${BACKUP_REMOTE_RETENTION_DAYS}d (cutoff ${CUTOFF_TS} UTC) in '${RCLONE_REMOTE}'..."

deleted_count=0
kept_count=0
skipped_count=0

while IFS= read -r rel_path; do
    [[ -z "$rel_path" ]] && continue
    base_name="$(basename "$rel_path")"
    if [[ "$base_name" =~ _backup_([0-9]{8})_([0-9]{6})Z\.(dump\.age|tar\.gz\.age)(\.sha256)?$ ]]; then
        snap_ts="${BASH_REMATCH[1]}${BASH_REMATCH[2]}"
        if [[ "$snap_ts" < "$CUTOFF_TS" ]]; then
            if [[ "$DRY_RUN" == "true" ]]; then
                echo "[DRY-RUN] DELETE ${RCLONE_REMOTE}/${rel_path} (snapshot ${snap_ts} < ${CUTOFF_TS})"
            else
                rclone deletefile "${RCLONE_REMOTE}/${rel_path}" \
                    --config "$RCLONE_CONFIG" \
                    --cache-dir "$RCLONE_CACHE_DIR"
            fi
            deleted_count=$((deleted_count + 1))
        else
            kept_count=$((kept_count + 1))
        fi
    else
        skipped_count=$((skipped_count + 1))
    fi
done < <(list_remote_files)

if [[ "$DRY_RUN" != "true" ]]; then
    rclone rmdirs "$RCLONE_REMOTE" \
        --config "$RCLONE_CONFIG" \
        --cache-dir "$RCLONE_CACHE_DIR" \
        --leave-root || true
fi

echo "==> [offsite-prune] Completed: deleted=${deleted_count}, kept=${kept_count}, skipped_non_snapshot=${skipped_count}"
