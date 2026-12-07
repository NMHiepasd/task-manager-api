#!/usr/bin/env bash
set -euo pipefail

# Fault-injection / chaos verification against docker-compose.prod.yml:
#   1. Stop redis-queue -> verify API still writes tasks + outbox_events, then recover on restart
#   2. SIGKILL api immediately after task creation -> verify outbox/Asynq recovery after restart
#   3. Simulate disk-full on bounded 64m /tmp tmpfs + read-only rootfs -> verify host isolation and /readyz=200

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.prod.yml}"
BASE_URL="${BASE_URL:-https://localhost}"
DB_USER="${DB_USER:-postgres}"
DB_NAME="${DB_NAME:-task_manager}"
WEBHOOK_TARGET_URL="${WEBHOOK_TARGET_URL:-https://httpbin.org/post}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Compose file:  ${COMPOSE_FILE}"
    echo "[DRY-RUN] Base URL:      ${BASE_URL}"
    echo "[DRY-RUN] Scenario 1:    Stop redis-queue -> create task -> start redis-queue -> verify outbox published"
    echo "[DRY-RUN] Scenario 2:    Create task -> SIGKILL api -> start api -> verify outbox published"
    echo "[DRY-RUN] Scenario 3:    Verify read-only /app + 64m /tmp tmpfs disk-full isolation -> verify /readyz=200"
    exit 0
fi

cleanup() {
    docker compose -f "$COMPOSE_FILE" start redis-queue >/dev/null 2>&1 || true
    docker compose -f "$COMPOSE_FILE" start api >/dev/null 2>&1 || true
    docker compose -f "$COMPOSE_FILE" exec -T api rm -f /tmp/chaos_fill >/dev/null 2>&1 || true
}
trap cleanup EXIT

TIMESTAMP="$(date +%s)"
COMMIT_SHA="$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")"
DATE_UTC="$(date -u +"%Y-%m-%d %H:%M:%SZ")"

psql_scalar() {
    local sql="$1"
    docker compose -f "$COMPOSE_FILE" exec -T db psql -U "$DB_USER" -d "$DB_NAME" -t -A -c "$sql" | tr -d ' \r\n'
}

wait_readyz() {
    for _ in $(seq 1 30); do
        if [[ "$(curl -skL -o /dev/null -w "%{http_code}" "${BASE_URL}/readyz")" == "200" ]]; then
            return 0
        fi
        sleep 2
    done
    return 1
}

wait_outbox_published() {
    local agg_id="$1"
    for _ in $(seq 1 20); do
        local st
        st="$(psql_scalar "SELECT status FROM outbox_events WHERE aggregate_id = '${agg_id}' ORDER BY created_at DESC LIMIT 1;")"
        if [[ "$st" == "published" ]]; then
            return 0
        fi
        sleep 2
    done
    return 1
}

echo "========================================================================"
echo "  TASK MANAGER API - FAULT INJECTION / CHAOS VERIFICATION"
echo "  Date:   ${DATE_UTC}"
echo "  Commit: ${COMMIT_SHA}"
echo "  Target: ${BASE_URL}"
echo "========================================================================"

wait_readyz || { echo "FAIL: /readyz is not 200 before starting chaos suite" >&2; exit 1; }

# Clear auth rate-limit keys so repeated local runs do not hit 429
docker compose -f "$COMPOSE_FILE" exec -T redis-cache sh -c 'if [ -n "$CACHE_REDIS_PASSWORD" ]; then redis-cli --no-auth-warning -a "$CACHE_REDIS_PASSWORD" --scan --pattern "ratelimit:auth:*" | xargs -r redis-cli --no-auth-warning -a "$CACHE_REDIS_PASSWORD" DEL >/dev/null; fi' 2>/dev/null || true

EMAIL="chaos_${TIMESTAMP}@example.com"
PASS="ChaosPass123!"
curl -skL -f -X POST "${BASE_URL}/api/v1/auth/register" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${EMAIL}\",\"password\":\"${PASS}\",\"full_name\":\"Chaos Tester\"}" >/dev/null

LOGIN_JSON="$(curl -skL -f -X POST "${BASE_URL}/api/v1/auth/login" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${EMAIL}\",\"password\":\"${PASS}\"}")"
TOKEN="$(printf '%s' "$LOGIN_JSON" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')"
if [[ -z "$TOKEN" ]]; then
    echo "FAIL: could not extract access_token" >&2
    exit 1
fi

WH_JSON="$(curl -skL -f -X POST "${BASE_URL}/api/v1/webhooks" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -d "{\"url\":\"${WEBHOOK_TARGET_URL}\",\"events\":[\"task.created\"]}")"
WH_ID="$(printf '%s' "$WH_JSON" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -n 1)"

# ------------------------------------------------------------------------------
# Scenario 1: Stop redis-queue during write -> Outbox persists & recovers
# ------------------------------------------------------------------------------
echo -n "[1/3] Stopping redis-queue, creating task, and verifying outbox recovery... "
docker compose -f "$COMPOSE_FILE" stop redis-queue >/dev/null
TASK1_JSON="$(curl -skL -f -X POST "${BASE_URL}/api/v1/tasks" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"title":"Chaos Redis Outage Task","priority":"high"}')"
TASK1_ID="$(printf '%s' "$TASK1_JSON" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -n 1)"
STATUS_WHILE_DOWN="$(psql_scalar "SELECT status FROM outbox_events WHERE aggregate_id = '${TASK1_ID}' ORDER BY created_at DESC LIMIT 1;")"
if [[ -z "$STATUS_WHILE_DOWN" || "$STATUS_WHILE_DOWN" == "published" ]]; then
    echo "FAILED (expected pending/processing/failed while redis-queue stopped, got '${STATUS_WHILE_DOWN}')" >&2
    exit 1
fi

docker compose -f "$COMPOSE_FILE" start redis-queue >/dev/null
if ! wait_outbox_published "$TASK1_ID"; then
    echo "FAILED (outbox event for ${TASK1_ID} did not reach published after redis-queue restart)" >&2
    exit 1
fi
echo "PASSED (while_down=${STATUS_WHILE_DOWN} -> recovered=published)"

# ------------------------------------------------------------------------------
# Scenario 2: SIGKILL api mid-flight -> Outbox & Asynq recover after restart
# ------------------------------------------------------------------------------
echo -n "[2/3] Sending SIGKILL to api right after task creation and verifying recovery... "
TASK2_JSON="$(curl -skL -f -X POST "${BASE_URL}/api/v1/tasks" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"title":"Chaos SIGKILL API Task","priority":"urgent"}')"
TASK2_ID="$(printf '%s' "$TASK2_JSON" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -n 1)"
docker compose -f "$COMPOSE_FILE" kill -s SIGKILL api >/dev/null
docker compose -f "$COMPOSE_FILE" start api >/dev/null
wait_readyz || { echo "FAILED (/readyz did not recover after SIGKILL)" >&2; exit 1; }
if ! wait_outbox_published "$TASK2_ID"; then
    echo "FAILED (outbox event for ${TASK2_ID} did not reach published after api SIGKILL)" >&2
    exit 1
fi
DELIVERY_COUNT="$(psql_scalar "SELECT COUNT(*) FROM webhook_deliveries WHERE webhook_id = '${WH_ID}';")"
echo "PASSED (task=${TASK2_ID} -> published, webhook_deliveries=${DELIVERY_COUNT})"

# ------------------------------------------------------------------------------
# Scenario 3: Disk-full simulation on bounded 64m /tmp tmpfs & read-only rootfs
# ------------------------------------------------------------------------------
echo -n "[3/3] Simulating disk-full on bounded /tmp tmpfs and verifying isolation... "
if docker compose -f "$COMPOSE_FILE" exec -T api sh -c 'touch /app/chaos_ro_test' >/dev/null 2>&1; then
    echo "FAILED (/app rootfs was writable)" >&2
    exit 1
fi
if docker compose -f "$COMPOSE_FILE" exec -T api sh -c 'dd if=/dev/zero of=/tmp/chaos_fill bs=1M count=70 >/dev/null 2>&1'; then
    echo "FAILED (writing 70MB to 64m /tmp tmpfs unexpectedly succeeded)" >&2
    exit 1
fi
docker compose -f "$COMPOSE_FILE" exec -T api rm -f /tmp/chaos_fill >/dev/null 2>&1 || true
wait_readyz || { echo "FAILED (/readyz unhealthy after /tmp tmpfs saturation)" >&2; exit 1; }
echo "PASSED (/app read-only enforced, 64m /tmp cap hit ENOSPC, /readyz=200)"

echo "========================================================================"
echo "  ALL FAULT-INJECTION CHECKS PASSED [3/3] (commit=${COMMIT_SHA})"
echo "========================================================================"
