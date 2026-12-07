#!/usr/bin/env bash
set -euo pipefail

# Seed synthetic tasks directly via PostgreSQL for restore-drill RTO benchmarking.
CONTAINER_NAME="${CONTAINER_NAME:-task_manager_db_prod}"
DB_USER="${DB_USER:-postgres}"
DB_NAME="${DB_NAME:-task_manager}"
TASK_COUNT="${TASK_COUNT:-100000}"
DRY_RUN=false

usage() {
    cat <<EOF
Usage: $(basename "$0") [--count N] [--dry-run] [-h|--help]

Seed N synthetic tasks into PostgreSQL (default: 100000) for restore RTO drills.

Environment variables:
  CONTAINER_NAME  PostgreSQL container name (default: task_manager_db_prod)
  DB_USER         PostgreSQL superuser/owner (default: postgres)
  DB_NAME         Target database (default: task_manager)
  TASK_COUNT      Number of tasks to insert (default: 100000)
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --count)
            TASK_COUNT="${2:-}"
            shift 2
            ;;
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

if ! [[ "$TASK_COUNT" =~ ^[1-9][0-9]*$ ]]; then
    echo "Error: TASK_COUNT must be a positive integer (got '$TASK_COUNT')" >&2
    exit 1
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Container:  ${CONTAINER_NAME}"
    echo "[DRY-RUN] Database:   ${DB_NAME} (user: ${DB_USER})"
    echo "[DRY-RUN] Task count: ${TASK_COUNT}"
    exit 0
fi

echo "==> Seeding ${TASK_COUNT} tasks into '${DB_NAME}' (${CONTAINER_NAME})..."
START_TS="$(date +%s)"

docker exec -i "$CONTAINER_NAME" psql -v ON_ERROR_STOP=1 -U "$DB_USER" -d "$DB_NAME" <<EOSQL
WITH seed_user AS (
    INSERT INTO users (email, password_hash, full_name, role)
    VALUES ('drill-seed@example.invalid', '\$2a\$10\$invalidhashforrestorebenchmarkonly00000000000000000000', 'Drill Seed User', 'user')
    ON CONFLICT DO NOTHING
    RETURNING id
),
target_user AS (
    SELECT id FROM seed_user
    UNION ALL
    (SELECT id FROM users WHERE deleted_at IS NULL ORDER BY created_at ASC LIMIT 1)
)
INSERT INTO tasks (creator_id, title, description, status, priority)
SELECT
    u.id,
    'Restore drill benchmark task #' || g,
    'Synthetic task payload for single-node backup and restore RTO verification (batch item ' || g || ').',
    (ARRAY['todo', 'in_progress', 'completed', 'cancelled'])[1 + (g % 4)],
    (ARRAY['low', 'medium', 'high', 'urgent'])[1 + (g % 4)]
FROM generate_series(1, ${TASK_COUNT}) AS g
CROSS JOIN (SELECT id FROM target_user LIMIT 1) AS u;

SELECT COUNT(*) AS total_tasks FROM tasks;
EOSQL

END_TS="$(date +%s)"
echo "==> Seeded ${TASK_COUNT} tasks in $((END_TS - START_TS))s"
