#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "==> [1/5] backup-minio.sh --dry-run with age recipient..."
out1="$(APP_ENV=production BACKUP_AGE_RECIPIENT=age1examplekey1234567890 bash "${ROOT_DIR}/scripts/backup-minio.sh" --dry-run)"
echo "$out1" | grep -q '\.tar\.gz\.age'
echo "$out1" | grep -q 'age (client-side)'

echo "==> [2/5] backup-minio.sh --dry-run rejects missing recipient in production..."
if APP_ENV=production BACKUP_AGE_RECIPIENT="" bash "${ROOT_DIR}/scripts/backup-minio.sh" --dry-run 2>/dev/null; then
    echo "FAIL: expected backup-minio.sh to reject missing BACKUP_AGE_RECIPIENT in production" >&2
    exit 1
fi

echo "==> [3/5] sync.sh --dry-run refuses unencrypted MinIO artifacts..."
mkdir -p "${TMP_DIR}/bad/minio/task-attachments_backup_20261201_020000Z"
touch "${TMP_DIR}/bad/minio/task-attachments_backup_20261201_020000Z/secret.png"
if BACKUP_ROOT="${TMP_DIR}/bad" RCLONE_REMOTE="offsite:bucket" bash "${ROOT_DIR}/deploy/offsite-sync/sync.sh" --dry-run 2>/dev/null; then
    echo "FAIL: expected sync.sh to refuse unencrypted MinIO directory" >&2
    exit 1
fi

mkdir -p "${TMP_DIR}/bad-tar/minio"
touch "${TMP_DIR}/bad-tar/minio/task-attachments_backup_20261201_020000Z.tar.gz"
if BACKUP_ROOT="${TMP_DIR}/bad-tar" RCLONE_REMOTE="offsite:bucket" bash "${ROOT_DIR}/deploy/offsite-sync/sync.sh" --dry-run 2>/dev/null; then
    echo "FAIL: expected sync.sh to refuse unencrypted .tar.gz archive" >&2
    exit 1
fi

echo "==> [4/5] sync.sh --dry-run accepts encrypted .tar.gz.age + .sha256..."
mkdir -p "${TMP_DIR}/good/minio"
touch "${TMP_DIR}/good/minio/task-attachments_backup_20261201_020000Z.tar.gz.age"
touch "${TMP_DIR}/good/minio/task-attachments_backup_20261201_020000Z.tar.gz.age.sha256"
out4="$(BACKUP_ROOT="${TMP_DIR}/good" RCLONE_REMOTE="offsite:bucket" bash "${ROOT_DIR}/deploy/offsite-sync/sync.sh" --dry-run)"
echo "$out4" | grep -q '\*\.tar\.gz\.age'

echo "==> [5/5] prune-remote.sh --dry-run prunes only expired snapshots by filename timestamp..."
TODAY_TS="$(date -u +"%Y%m%d_020000Z")"
cat <<EOF > "${TMP_DIR}/remote-files.txt"
postgres/task_manager_backup_20200101_020000Z.dump.age
postgres/task_manager_backup_20200101_020000Z.dump.age.sha256
minio/task-attachments_backup_20200101_020000Z.tar.gz.age
minio/task-attachments_backup_20200101_020000Z.tar.gz.age.sha256
minio/task-attachments_backup_${TODAY_TS}.tar.gz.age
minio/task-attachments_backup_${TODAY_TS}.tar.gz.age.sha256
EOF

out5="$(RCLONE_REMOTE="offsite:bucket" BACKUP_REMOTE_RETENTION_DAYS=30 RCLONE_TEST_LIST_FILE="${TMP_DIR}/remote-files.txt" bash "${ROOT_DIR}/deploy/offsite-sync/prune-remote.sh" --dry-run)"
echo "$out5" | grep -q "DELETE offsite:bucket/minio/task-attachments_backup_20200101_020000Z.tar.gz.age"
if echo "$out5" | grep -q "DELETE.*${TODAY_TS}"; then
    echo "FAIL: prune-remote.sh marked active snapshot ${TODAY_TS} for deletion" >&2
    exit 1
fi
echo "$out5" | grep -q "deleted=4, kept=2, skipped_non_snapshot=0"

echo "ALL DRY-RUN CHECKS PASSED"
