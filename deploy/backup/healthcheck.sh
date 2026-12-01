#!/usr/bin/env bash
set -euo pipefail

BACKUP_MARKER_FILE="${BACKUP_MARKER_FILE:-/backups/last_success}"
BACKUP_MAX_AGE_HOURS="${BACKUP_MAX_AGE_HOURS:-26}"

if ! [[ "$BACKUP_MAX_AGE_HOURS" =~ ^[0-9]+$ ]]; then
    echo "UNHEALTHY: BACKUP_MAX_AGE_HOURS must be a non-negative integer" >&2
    exit 1
fi

if [[ ! -f "$BACKUP_MARKER_FILE" ]]; then
    echo "UNHEALTHY: marker file '${BACKUP_MARKER_FILE}' not found" >&2
    exit 1
fi

MARKER_TS="$(tr -d '[:space:]' < "$BACKUP_MARKER_FILE")"
if ! [[ "$MARKER_TS" =~ ^[0-9]+$ ]]; then
    echo "UNHEALTHY: invalid timestamp in '${BACKUP_MARKER_FILE}'" >&2
    exit 1
fi

NOW_TS="$(date +%s)"
AGE_SECONDS=$((NOW_TS - MARKER_TS))
MAX_AGE_SECONDS=$((BACKUP_MAX_AGE_HOURS * 3600))

if (( AGE_SECONDS > MAX_AGE_SECONDS )); then
    echo "UNHEALTHY: last backup is ${AGE_SECONDS}s old (max ${MAX_AGE_SECONDS}s)" >&2
    exit 1
fi

exit 0
