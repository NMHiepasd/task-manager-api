#!/usr/bin/env bash
set -euo pipefail

COVERAGE_FILE="${1:-coverage.out}"
REPORT_FILE="${2:-coverage-by-package.txt}"

if [[ ! -f "$COVERAGE_FILE" ]]; then
    echo "Error: coverage profile '$COVERAGE_FILE' not found" >&2
    exit 1
fi

calc_coverage() {
    local prefix="$1"
    awk -v pfx="$prefix" '
        NR == 1 { next }
        index($1, pfx) == 1 {
            total += $2
            if ($3 > 0) covered += $2
        }
        END {
            if (total == 0) {
                printf "0.0"
            } else {
                printf "%.1f", (covered * 100.0) / total
            }
        }
    ' "$COVERAGE_FILE"
}

# Generate per-package coverage summary report
{
    echo "Package Coverage Summary (${COVERAGE_FILE})"
    echo "=========================================="
    awk '
        NR == 1 { next }
        {
            split($1, parts, ":")
            file = parts[1]
            n = split(file, segs, "/")
            pkg = segs[1]
            for (i = 2; i < n; i++) pkg = pkg "/" segs[i]
            total[pkg] += $2
            if ($3 > 0) covered[pkg] += $2
        }
        END {
            for (pkg in total) {
                printf "%-48s %5.1f%% (%d/%d statements)\n", pkg, (covered[pkg] * 100.0) / total[pkg], covered[pkg], total[pkg]
            }
        }
    ' "$COVERAGE_FILE" | sort
} | tee "$REPORT_FILE"

echo ""
echo "Checking critical package & component coverage thresholds:"

failed=0
check_threshold() {
    local label="$1"
    local prefix="$2"
    local min_pct="$3"
    local actual
    actual="$(calc_coverage "$prefix")"
    if awk -v a="$actual" -v m="$min_pct" 'BEGIN { exit !(a+0 < m+0) }'; then
        echo "  FAIL: ${label} coverage ${actual}% < ${min_pct}%" >&2
        failed=1
    else
        echo "  PASS: ${label} coverage ${actual}% >= ${min_pct}%"
    fi
}

check_threshold "internal/service"                 "task-manager-api/internal/service/"            "65.0"
check_threshold "internal/authz"                   "task-manager-api/internal/authz/"              "80.0"
check_threshold "internal/service/auth_service.go" "task-manager-api/internal/service/auth_service.go:" "70.0"
check_threshold "internal/worker/outbox_relay.go"  "task-manager-api/internal/worker/outbox_relay.go:" "70.0"

if [[ "$failed" -ne 0 ]]; then
    exit 1
fi
