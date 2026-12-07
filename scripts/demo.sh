#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
DEMO_EMAIL="${DEMO_EMAIL:-demo@taskmanager.local}"
DEMO_PASSWORD="${DEMO_PASSWORD:-DemoPass123!}"
DEMO_NAME="${DEMO_NAME:-Demo User}"
DRY_RUN=false

if [[ "${1:-}" == "--dry-run" ]]; then
    DRY_RUN=true
fi

if [[ "$DRY_RUN" == "true" ]]; then
    echo "[DRY-RUN] Would create .env from .env.example if missing"
    echo "[DRY-RUN] Would run: docker compose up -d --build"
    echo "[DRY-RUN] Would wait for ${BASE_URL}/readyz -> 200"
    echo "[DRY-RUN] Would register/login '${DEMO_EMAIL}', create demo project, 3 tasks, and webhook"
    echo "[DRY-RUN] Swagger: ${BASE_URL}/swagger/index.html | Grafana: http://localhost:3001"
    exit 0
fi

if [[ ! -f ".env" && -f ".env.example" ]]; then
    echo "==> Creating .env from .env.example..."
    cp .env.example .env
fi

echo "==> Starting demo stack (db, migration, redis, minio, api, prometheus, grafana, adminer)..."
docker compose up -d --build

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

echo "==> Seeding demo user, project, tasks, and webhook..."
curl -fsS -X POST "${BASE_URL}/api/v1/auth/register" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\",\"full_name\":\"${DEMO_NAME}\"}" >/dev/null 2>&1 || true

LOGIN_JSON="$(curl -fsS -X POST "${BASE_URL}/api/v1/auth/login" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\"}")"

TOKEN="$(printf '%s' "$LOGIN_JSON" | python3 -c "import json,sys; print(json.load(sys.stdin)['data']['access_token'])" 2>/dev/null || printf '%s' "$LOGIN_JSON" | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')"

if [[ -z "$TOKEN" ]]; then
    echo "Error: failed to extract access_token from login response" >&2
    exit 1
fi

PROJECT_JSON="$(curl -fsS -X POST "${BASE_URL}/api/v1/projects" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"name":"Demo Workspace","description":"Sample project seeded by make demo","color":"#2563eb"}' || true)"

PROJECT_ID="$(printf '%s' "$PROJECT_JSON" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -n 1)"

for item in \
    '{"title":"Explore Swagger OpenAPI docs","description":"Test endpoints interactively","status":"completed","priority":"low"}' \
    '{"title":"Inspect Grafana Host & API dashboards","description":"Check RED metrics and cAdvisor panels","status":"in_progress","priority":"high"}' \
    '{"title":"Trigger a webhook delivery","description":"Verify transactional outbox processing","status":"todo","priority":"medium"}'; do
    if [[ -n "$PROJECT_ID" ]]; then
        payload="${item%\}},\"project_id\":\"${PROJECT_ID}\"}"
    else
        payload="$item"
    fi
    curl -fsS -X POST "${BASE_URL}/api/v1/tasks" \
        -H "Authorization: Bearer ${TOKEN}" \
        -H "Content-Type: application/json" \
        -d "$payload" >/dev/null || true
done

curl -fsS -X POST "${BASE_URL}/api/v1/webhooks" \
    -H "Authorization: Bearer ${TOKEN}" \
    -H "Content-Type: application/json" \
    -d '{"url":"https://httpbin.org/post","events":["task.created","task.updated"]}' >/dev/null 2>&1 || true

echo ""
echo "========================================================================"
echo "  TASK MANAGER API - DEMO ENVIRONMENT READY"
echo "========================================================================"
echo "  Swagger UI:      ${BASE_URL}/swagger/index.html"
echo "  Grafana:         http://localhost:3001  (admin / admin)"
echo "  Prometheus:      http://localhost:9090"
echo "  Adminer (DB):    http://localhost:8081"
echo "  Demo User:       ${DEMO_EMAIL} / ${DEMO_PASSWORD}"
echo "  API Collection:  ./bruno/"
echo "========================================================================"
