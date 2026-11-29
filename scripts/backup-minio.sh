#!/usr/bin/env bash
set -euo pipefail
umask 077

# Configuration from environment
BACKUP_DIR="${BACKUP_DIR:-./backups/minio}"
BACKUP_RETENTION_COUNT="${BACKUP_RETENTION_COUNT:-7}"
S3_ENDPOINT="${S3_ENDPOINT:-minio:9000}"
S3_BUCKET_NAME="${S3_BUCKET_NAME:-task-attachments}"
S3_ACCESS_KEY="${S3_ACCESS_KEY:-task_s3_admin}"
S3_SECRET_KEY="${S3_SECRET_KEY:-}"
S3_USE_SSL="${S3_USE_SSL:-false}"
DOCKER_NETWORK="${DOCKER_NETWORK:-}"
MC_IMAGE="${MC_IMAGE:-cgr.dev/chainguard/minio:latest@sha256:59953701f8f8d0de81aab456f0b0b6c0a1804119415559bf7ede79d944108879}"
DRY_RUN=false

usage() {
    cat <<EOF
Usage: $(basename "$0") [--dry-run] [-h|--help]

Mirror a MinIO/S3 bucket into a timestamped backup directory using mc mirror with retention pruning.

Modes:
  - Direct mc mode: used when 'mc' is installed in PATH (e.g. inside backup container).
  - Docker mode: used when 'mc' is not in PATH; runs MC_IMAGE attached to DOCKER_NETWORK.

Environment variables:
  BACKUP_DIR              Destination directory (default: ./backups/minio)
  BACKUP_RETENTION_COUNT  Number of newest snapshots to keep (default: 7)
  S3_ENDPOINT             MinIO endpoint host:port (default: minio:9000)
  S3_BUCKET_NAME          Bucket to mirror (default: task-attachments)
  S3_ACCESS_KEY           MinIO access key (default: task_s3_admin)
  S3_SECRET_KEY           MinIO secret key (required, never logged)
  S3_USE_SSL              Set 'true' for https:// endpoint (default: false)
  DOCKER_NETWORK          Docker network for mc container mode (auto-detected if empty)
  MC_IMAGE                MinIO client image for Docker mode
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --dry-run)
            DRY_RUN=true
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Error: unknown argument '$1'" >&2
            usage >&2
            exit 2
            ;;
    esac
done

if ! [[ "$BACKUP_RETENTION_COUNT" =~ ^[1-9][0-9]*$ ]]; then
    echo "Error: BACKUP_RETENTION_COUNT must be a positive integer (got '$BACKUP_RETENTION_COUNT')" >&2
    exit 1
fi

SCHEME="http"
if [[ "$S3_USE_SSL" == "true" ]]; then
    SCHEME="https"
fi
S3_URL="${SCHEME}://${S3_ENDPOINT}"

TIMESTAMP="$(date -u +"%Y%m%d_%H%M%SZ")"
SNAPSHOT_NAME="${S3_BUCKET_NAME}_backup_${TIMESTAMP}"
SNAPSHOT_DIR="${BACKUP_DIR}/${SNAPSHOT_NAME}"
TEMP_DIR="${SNAPSHOT_DIR}.tmp"
MC_TMP_DIR=""

cleanup() {
    if [[ -d "$TEMP_DIR" ]]; then
        rm -rf "$TEMP_DIR"
    fi
    if [[ -n "$MC_TMP_DIR" && -d "$MC_TMP_DIR" ]]; then
        rm -rf "$MC_TMP_DIR"
    fi
}
trap cleanup EXIT

if command -v mc >/dev/null 2>&1; then
    MODE_DESC="direct mc (${S3_URL})"
else
    MODE_DESC="docker mc (${MC_IMAGE} -> ${S3_URL})"
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Mode:       ${MODE_DESC}"
    echo "[DRY-RUN] Bucket:     ${S3_BUCKET_NAME}"
    echo "[DRY-RUN] Snapshot:   ${SNAPSHOT_DIR}"
    echo "[DRY-RUN] Retention:  keep newest ${BACKUP_RETENTION_COUNT} snapshot(s) in ${BACKUP_DIR}"
    exit 0
fi

if [[ -z "$S3_SECRET_KEY" ]]; then
    echo "Error: S3_SECRET_KEY is required" >&2
    exit 1
fi

mkdir -p "$BACKUP_DIR" "$TEMP_DIR"

echo "==> Mirroring MinIO bucket '${S3_BUCKET_NAME}' via ${MODE_DESC}..."
if command -v mc >/dev/null 2>&1; then
    MC_TMP_DIR="$(mktemp -d)"
    mc --config-dir "$MC_TMP_DIR" alias set src "$S3_URL" "$S3_ACCESS_KEY" "$S3_SECRET_KEY" >/dev/null
    mc --config-dir "$MC_TMP_DIR" mirror --overwrite "src/${S3_BUCKET_NAME}" "$TEMP_DIR"
else
    if ! command -v docker >/dev/null 2>&1; then
        echo "Error: neither mc nor docker is available in PATH" >&2
        exit 1
    fi
    if [[ -z "$DOCKER_NETWORK" ]]; then
        DOCKER_NETWORK="$(docker network ls --filter "name=task_network_prod" --format "{{.Name}}" | head -n 1 || true)"
        if [[ -z "$DOCKER_NETWORK" ]]; then
            DOCKER_NETWORK="$(docker network ls --filter "name=task_network" --format "{{.Name}}" | head -n 1 || true)"
        fi
    fi
    if [[ -z "$DOCKER_NETWORK" ]]; then
        echo "Error: could not detect Docker network; set DOCKER_NETWORK explicitly" >&2
        exit 1
    fi

    ABS_TEMP_DIR="$(cd "$TEMP_DIR" && { pwd -W 2>/dev/null || pwd; })"
    MSYS_NO_PATHCONV=1 docker run --rm \
        --network "$DOCKER_NETWORK" \
        -v "${ABS_TEMP_DIR}:/backup" \
        -e "MC_CONFIG_DIR=/tmp/mc" \
        -e "S3_URL=${S3_URL}" \
        -e "S3_ACCESS_KEY=${S3_ACCESS_KEY}" \
        -e "S3_SECRET_KEY=${S3_SECRET_KEY}" \
        -e "S3_BUCKET_NAME=${S3_BUCKET_NAME}" \
        --entrypoint sh \
        "$MC_IMAGE" \
        -c 'mc alias set src "$S3_URL" "$S3_ACCESS_KEY" "$S3_SECRET_KEY" >/dev/null && mc mirror --overwrite "src/${S3_BUCKET_NAME}" /backup'
fi

mv "$TEMP_DIR" "$SNAPSHOT_DIR"
SNAPSHOT_SIZE="$(du -sh "$SNAPSHOT_DIR" | cut -f1)"
echo "==> MinIO backup completed successfully!"
echo "    Snapshot: ${SNAPSHOT_DIR} (${SNAPSHOT_SIZE})"

# Prune snapshots older than the newest BACKUP_RETENTION_COUNT
count=0
pruned=0
while IFS= read -r existing_dir; do
    count=$((count + 1))
    if (( count > BACKUP_RETENTION_COUNT )); then
        rm -rf "$existing_dir"
        pruned=$((pruned + 1))
    fi
done < <(find "$BACKUP_DIR" -maxdepth 1 -type d -name "${S3_BUCKET_NAME}_backup_*" | sort -r)

if (( pruned > 0 )); then
    echo "    Pruned:   ${pruned} old snapshot(s) (retention: ${BACKUP_RETENTION_COUNT})"
fi
