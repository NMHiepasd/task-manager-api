#!/usr/bin/env bash
set -euo pipefail
umask 077

# Configuration from environment
BACKUP_DIR="${BACKUP_DIR:-./backups/minio}"
BACKUP_RETENTION_COUNT="${BACKUP_RETENTION_COUNT:-7}"
S3_ENDPOINT="${S3_ENDPOINT:-minio:9000}"
S3_BUCKET_NAME="${S3_BUCKET_NAME:-task-attachments}"
S3_ACCESS_KEY="${BACKUP_S3_ACCESS_KEY:-${S3_ACCESS_KEY:-backup_s3_ro}}"
S3_SECRET_KEY="${BACKUP_S3_SECRET_KEY:-${S3_SECRET_KEY:-}}"
S3_USE_SSL="${S3_USE_SSL:-false}"
DOCKER_NETWORK="${DOCKER_NETWORK:-}"
MC_IMAGE="${MC_IMAGE:-cgr.dev/chainguard/minio:latest@sha256:59953701f8f8d0de81aab456f0b0b6c0a1804119415559bf7ede79d944108879}"
BACKUP_AGE_RECIPIENT="${BACKUP_AGE_RECIPIENT:-}"
BACKUP_ALLOW_UNENCRYPTED="${BACKUP_ALLOW_UNENCRYPTED:-false}"
BACKUP_REQUIRE_ENCRYPTION="${BACKUP_REQUIRE_ENCRYPTION:-false}"
DRY_RUN=false

usage() {
    cat <<EOF
Usage: $(basename "$0") [--dry-run] [-h|--help]

Mirror a MinIO/S3 bucket into a compressed tar.gz archive, encrypt client-side with age
(per ADR-0027), write a SHA-256 checksum sidecar, and prune old local archives.

Modes:
  - Direct mc mode: used when 'mc' is installed in PATH (e.g. inside backup container).
  - Docker mode: used when 'mc' is not in PATH; runs MC_IMAGE attached to DOCKER_NETWORK.

Environment variables:
  BACKUP_DIR                Destination directory (default: ./backups/minio)
  BACKUP_RETENTION_COUNT    Number of newest archives to keep (default: 7)
  S3_ENDPOINT               MinIO endpoint host:port (default: minio:9000)
  S3_BUCKET_NAME            Bucket to mirror (default: task-attachments)
  BACKUP_S3_ACCESS_KEY      Read-only MinIO access key (default: backup_s3_ro; falls back to S3_ACCESS_KEY)
  BACKUP_S3_SECRET_KEY      Read-only MinIO secret key (required, never logged; falls back to S3_SECRET_KEY)
  S3_USE_SSL                Set 'true' for https:// endpoint (default: false)
  DOCKER_NETWORK            Docker network for mc container mode (auto-detected if empty)
  MC_IMAGE                  MinIO client image for Docker mode
  BACKUP_AGE_RECIPIENT      age public key (age1...) to encrypt archive into .tar.gz.age
  BACKUP_ALLOW_UNENCRYPTED  Set 'true' to allow unencrypted .tar.gz when recipient is empty
  BACKUP_REQUIRE_ENCRYPTION Set 'true' (or APP_ENV=production) to fail when recipient is missing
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

if [[ -z "$BACKUP_AGE_RECIPIENT" && "$BACKUP_ALLOW_UNENCRYPTED" != "true" ]]; then
    if [[ "$BACKUP_REQUIRE_ENCRYPTION" == "true" || "${APP_ENV:-}" == "production" ]]; then
        echo "Error: BACKUP_AGE_RECIPIENT is required in production unless BACKUP_ALLOW_UNENCRYPTED=true" >&2
        exit 1
    fi
fi

if [[ -n "$BACKUP_AGE_RECIPIENT" && "$DRY_RUN" != "true" ]] && ! command -v age >/dev/null 2>&1; then
    echo "Error: age CLI not found in PATH but BACKUP_AGE_RECIPIENT is set" >&2
    exit 1
fi

SCHEME="http"
if [[ "$S3_USE_SSL" == "true" ]]; then
    SCHEME="https"
fi
S3_URL="${SCHEME}://${S3_ENDPOINT}"

TIMESTAMP="$(date -u +"%Y%m%d_%H%M%SZ")"
SNAPSHOT_NAME="${S3_BUCKET_NAME}_backup_${TIMESTAMP}"
TAR_BASENAME="${SNAPSHOT_NAME}.tar.gz"
ENCRYPTED_BASENAME="${TAR_BASENAME}.age"

if [[ -n "$BACKUP_AGE_RECIPIENT" ]]; then
    FINAL_BASENAME="$ENCRYPTED_BASENAME"
else
    FINAL_BASENAME="$TAR_BASENAME"
fi
FINAL_FILE="${BACKUP_DIR}/${FINAL_BASENAME}"
CHECKSUM_FILE="${FINAL_FILE}.sha256"

STAGING_DIR=""
TEMP_DIR=""
TEMP_TAR=""
TEMP_ENCRYPTED_FILE=""
MC_TMP_DIR=""

cleanup() {
    if [[ -n "$STAGING_DIR" && -d "$STAGING_DIR" ]]; then
        rm -rf "$STAGING_DIR"
    fi
    if [[ -n "$MC_TMP_DIR" && -d "$MC_TMP_DIR" ]]; then
        rm -rf "$MC_TMP_DIR"
    fi
}
trap cleanup EXIT

compute_sha256() {
    local target_dir="$1"
    local target_name="$2"
    local out_file="$3"

    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$target_dir" && sha256sum "$target_name") > "$out_file"
    elif command -v shasum >/dev/null 2>&1; then
        (cd "$target_dir" && shasum -a 256 "$target_name") > "$out_file"
    else
        echo "Error: neither sha256sum nor shasum is available" >&2
        return 1
    fi
}

if command -v mc >/dev/null 2>&1; then
    MODE_DESC="direct mc (${S3_URL})"
else
    MODE_DESC="docker mc (${MC_IMAGE} -> ${S3_URL})"
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Mode:       ${MODE_DESC}"
    echo "[DRY-RUN] Bucket:     ${S3_BUCKET_NAME}"
    echo "[DRY-RUN] Archive:    ${FINAL_FILE}"
    echo "[DRY-RUN] Checksum:   ${CHECKSUM_FILE}"
    echo "[DRY-RUN] Encryption: $( [[ -n "$BACKUP_AGE_RECIPIENT" ]] && echo "age (client-side)" || echo "unencrypted (non-production)" )"
    echo "[DRY-RUN] Retention:  keep newest ${BACKUP_RETENTION_COUNT} archive(s) in ${BACKUP_DIR}"
    exit 0
fi

if [[ -z "$S3_SECRET_KEY" ]]; then
    echo "Error: S3_SECRET_KEY is required" >&2
    exit 1
fi

mkdir -p "$BACKUP_DIR"
ABS_BACKUP_DIR="$(cd "$BACKUP_DIR" && pwd)"
STAGING_PARENT="$(dirname "$ABS_BACKUP_DIR")"
FALLBACK_STAGING_ROOT="${TMPDIR:-/tmp}"
if [[ "$STAGING_PARENT" != "$ABS_BACKUP_DIR" && -w "$STAGING_PARENT" ]]; then
    STAGING_DIR="$(mktemp -d "${STAGING_PARENT}/.staging.${SNAPSHOT_NAME}.XXXXXX")"
else
    echo "Warning: staging parent '${STAGING_PARENT}' is not writable; falling back to '${FALLBACK_STAGING_ROOT}' (cross-filesystem mv may not be atomic)" >&2
    STAGING_DIR="$(mktemp -d "${FALLBACK_STAGING_ROOT}/staging.${SNAPSHOT_NAME}.XXXXXX")"
fi
TEMP_DIR="${STAGING_DIR}/mirror"
mkdir -p "$TEMP_DIR"
TEMP_TAR="${STAGING_DIR}/${TAR_BASENAME}"
TEMP_ENCRYPTED_FILE="${STAGING_DIR}/${ENCRYPTED_BASENAME}"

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

echo "==> Packing tar.gz archive..."
tar -czf "$TEMP_TAR" -C "$TEMP_DIR" .
rm -rf "$TEMP_DIR"
TEMP_DIR=""

STAGING_FINAL_FILE="${STAGING_DIR}/${FINAL_BASENAME}"
STAGING_CHECKSUM_FILE="${STAGING_FINAL_FILE}.sha256"

if [[ -n "$BACKUP_AGE_RECIPIENT" ]]; then
    echo "==> Encrypting MinIO archive with age..."
    age -r "$BACKUP_AGE_RECIPIENT" -o "$TEMP_ENCRYPTED_FILE" "$TEMP_TAR"
    rm -f "$TEMP_TAR"
fi

compute_sha256 "$STAGING_DIR" "$FINAL_BASENAME" "$STAGING_CHECKSUM_FILE"
if ! mv "$STAGING_FINAL_FILE" "$FINAL_FILE"; then
    rm -f "$FINAL_FILE"
    exit 1
fi
if ! mv "$STAGING_CHECKSUM_FILE" "$CHECKSUM_FILE"; then
    rm -f "$FINAL_FILE" "$CHECKSUM_FILE"
    exit 1
fi

ARCHIVE_SIZE="$(du -sh "$FINAL_FILE" | cut -f1)"
echo "==> MinIO backup completed successfully!"
echo "    Archive:  ${FINAL_FILE} (${ARCHIVE_SIZE})"
echo "    Checksum: ${CHECKSUM_FILE}"

# Prune archives older than the newest BACKUP_RETENTION_COUNT (and remove any legacy plaintext dirs)
count=0
pruned=0
while IFS= read -r existing_file; do
    count=$((count + 1))
    if (( count > BACKUP_RETENTION_COUNT )); then
        rm -f "$existing_file" "${existing_file}.sha256"
        pruned=$((pruned + 1))
    fi
done < <(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name "${S3_BUCKET_NAME}_backup_*.tar.gz.age" -o -name "${S3_BUCKET_NAME}_backup_*.tar.gz" \) | sort -r)

while IFS= read -r legacy_dir; do
    rm -rf "$legacy_dir"
    pruned=$((pruned + 1))
done < <(find "$BACKUP_DIR" -maxdepth 1 -type d -name "${S3_BUCKET_NAME}_backup_*")

# Clean up orphaned staging directories older than 24h (e.g., after OOM/SIGKILL bypassing trap)
if [[ -n "${STAGING_PARENT:-}" && -d "$STAGING_PARENT" ]]; then
    find "$STAGING_PARENT" -maxdepth 1 -type d -name ".staging.${S3_BUCKET_NAME}_backup_*" -mtime +0 -exec rm -rf {} + 2>/dev/null || true
fi
if [[ -n "${FALLBACK_STAGING_ROOT:-}" && -d "$FALLBACK_STAGING_ROOT" ]]; then
    find "$FALLBACK_STAGING_ROOT" -maxdepth 1 -type d -name "staging.${S3_BUCKET_NAME}_backup_*" -mtime +0 -exec rm -rf {} + 2>/dev/null || true
fi

if (( pruned > 0 )); then
    echo "    Pruned:   ${pruned} old archive(s)/legacy dir(s) (retention: ${BACKUP_RETENTION_COUNT})"
fi
