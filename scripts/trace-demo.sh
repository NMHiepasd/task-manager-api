#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
JAEGER_URL="${JAEGER_URL:-http://127.0.0.1:16686}"
DEMO_EMAIL="${DEMO_EMAIL:-tracedemo@taskmanager.local}"
DEMO_PASSWORD="${DEMO_PASSWORD:-TraceDemo123!}"
DEMO_NAME="${DEMO_NAME:-Trace Demo User}"
WEBHOOK_URL="${TRACE_DEMO_WEBHOOK_URL:-https://httpbin.org/post}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

gen_hex() {
    local bytes="$1"
    if command -v openssl >/dev/null 2>&1; then
        openssl rand -hex "$bytes"
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c "import secrets; print(secrets.token_hex(${bytes}))"
    else
        od -An -N"$bytes" -tx1 /dev/urandom | tr -d ' \n'
    fi
}

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Would run: docker compose -f docker-compose.yml -f docker-compose.tracing.yml up -d --build"
    echo "[DRY-RUN] Would wait for ${BASE_URL}/readyz and ${JAEGER_URL}"
    echo "[DRY-RUN] Would register/login '${DEMO_EMAIL}', ensure webhook '${WEBHOOK_URL}' for task.created"
    echo "[DRY-RUN] Would POST /api/v1/tasks with W3C traceparent, wait for outbox -> webhook delivery, and print ${JAEGER_URL}/trace/<trace_id>"
    exit 0
fi

if [[ ! -f ".env" && -f ".env.example" ]]; then
    echo "==> Creating .env from .env.example..."
    cp .env.example .env
fi

echo "==> Starting stack with local Jaeger tracing overlay..."
docker compose -f docker-compose.yml -f docker-compose.tracing.yml up -d --build

echo -n "==> Waiting for API readiness (${BASE_URL}/readyz)... "
READY=false
for _ in $(seq 1 30); do
    if curl -fsS "${BASE_URL}/readyz" >/dev/null 2>&1; then
        READY=true
        break
    fi
    sleep 2
done
if [[ "$READY" != "true" ]]; then
    echo "FAILED"
    docker compose logs --tail=50 api
    exit 1
fi
echo "OK"

echo -n "==> Waiting for Jaeger UI (${JAEGER_URL})... "
JAEGER_READY=false
for _ in $(seq 1 20); do
    if curl -fsS "${JAEGER_URL}/" >/dev/null 2>&1; then
        JAEGER_READY=true
        break
    fi
    sleep 1
done
if [[ "$JAEGER_READY" != "true" ]]; then
    echo "FAILED"
    docker compose -f docker-compose.yml -f docker-compose.tracing.yml logs --tail=30 jaeger
    exit 1
fi
echo "OK"

echo "==> Registering / logging in trace demo user..."
curl -fsS -X POST "${BASE_URL}/api/v1/auth/register" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\",\"full_name\":\"${DEMO_NAME}\"}" >/dev/null 2>&1 || true

LOGIN_JSON="$(curl -fsS -X POST "${BASE_URL}/api/v1/auth/login" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\"}")"

TOKEN="$(printf '%s' "$LOGIN_JSON" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')"
if [[ -z "$TOKEN" ]]; then
    echo "Error: failed to extract access_token from login response" >&2
    exit 1
fi

echo "==> Ensuring webhook subscription for task.created (${WEBHOOK_URL})..."
EXISTING_WEBHOOKS="$(curl -fsS "${BASE_URL}/api/v1/webhooks" -H "Authorization: Bearer ${TOKEN}" || true)"
if ! printf '%s' "$EXISTING_WEBHOOKS" | grep -q "${WEBHOOK_URL}"; then
    curl -fsS -X POST "${BASE_URL}/api/v1/webhooks" \
        -H "Authorization: Bearer ${TOKEN}" \
        -H "Content-Type: application/json" \
        -d "{\"url\":\"${WEBHOOK_URL}\",\"events\":[\"task.created\"]}" >/dev/null
fi

TRACE_ID="$(gen_hex 16)"
SPAN_ID="$(gen_hex 8)"
TRACEPARENT="00-${TRACE_ID}-${SPAN_ID}-01"

echo "==> Creating traced task (trace_id=${TRACE_ID})..."
curl -fsS -X POST "${BASE_URL}/api/v1/tasks" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -H "traceparent: ${TRACEPARENT}" \
    -d "{\"title\":\"Trace Demo Task $(date -u +%H:%M:%S)\",\"description\":\"End-to-end HTTP -> Outbox -> Asynq -> Webhook trace\",\"priority\":\"high\"}" >/dev/null

echo -n "==> Waiting for outbox relay & webhook delivery spans in Jaeger... "
FOUND=false
for _ in $(seq 1 20); do
    TRACE_JSON="$(curl -fsS "${JAEGER_URL}/api/traces/${TRACE_ID}" 2>/dev/null || true)"
    if printf '%s' "$TRACE_JSON" | grep -q "webhook.deliver"; then
        FOUND=true
        break
    fi
    sleep 1
done
if [[ "$FOUND" == "true" ]]; then
    echo "OK (HTTP -> outbox.dispatch -> webhook.deliver captured)"
else
    echo "PARTIAL (trace ingested; webhook delivery may still be in flight)"
fi

echo ""
echo "==> Sample RFC 9457 error response with trace_id:"
ERR_TRACE_ID="$(gen_hex 16)"
ERR_SPAN_ID="$(gen_hex 8)"
curl -sS "${BASE_URL}/api/v1/tasks/not-a-valid-uuid" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "traceparent: 00-${ERR_TRACE_ID}-${ERR_SPAN_ID}-01"
echo ""
echo ""
echo "========================================================================"
echo "  DISTRIBUTED TRACE DEMO READY"
echo "========================================================================"
echo "  End-to-end Trace URL:  ${JAEGER_URL}/trace/${TRACE_ID}"
echo "  Error Trace URL:       ${JAEGER_URL}/trace/${ERR_TRACE_ID}"
echo "  Jaeger UI:             ${JAEGER_URL}"
echo "========================================================================"
