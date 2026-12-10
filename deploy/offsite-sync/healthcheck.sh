#!/usr/bin/env bash
set -euo pipefail

BACKUP_OFFSITE_MARKER_FILE="${BACKUP_OFFSITE_MARKER_FILE:-/var/lib/offsite-metrics/last_offsite_success}"
BACKUP_OFFSITE_MAX_AGE_HOURS="${BACKUP_OFFSITE_MAX_AGE_HOURS:-28}"

if ! [[ "$BACKUP_OFFSITE_MAX_AGE_HOURS" =~ ^[0-9]+$ ]]; then
    echo "UNHEALTHY: BACKUP_OFFSITE_MAX_AGE_HOURS must be a non-negative integer" >&2
    exit 1
fi

if [[ ! -f "$BACKUP_OFFSITE_MARKER_FILE" ]]; then
    echo "UNHEALTHY: marker file '${BACKUP_OFFSITE_MARKER_FILE}' not found" >&2
    exit 1
fi

MARKER_TS="$(tr -d '[:space:]' < "$BACKUP_OFFSITE_MARKER_FILE")"
if ! [[ "$MARKER_TS" =~ ^[0-9]+$ ]]; then
    echo "UNHEALTHY: invalid timestamp in '${BACKUP_OFFSITE_MARKER_FILE}'" >&2
    exit 1
fi

NOW_TS="$(date +%s)"
AGE_SECONDS=$((NOW_TS - MARKER_TS))
MAX_AGE_SECONDS=$((BACKUP_OFFSITE_MAX_AGE_HOURS * 3600))

if (( AGE_SECONDS > MAX_AGE_SECONDS )); then
    echo "UNHEALTHY: last off-site sync is ${AGE_SECONDS}s old (max ${MAX_AGE_SECONDS}s)" >&2
    exit 1
fi

exit 0
