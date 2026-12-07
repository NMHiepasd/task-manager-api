# Reliability & Fault-Injection Tests

This document records deliberate fault-injection tests executed via [`scripts/chaos-test.sh`](../scripts/chaos-test.sh) against the single-node production Compose stack (`docker-compose.prod.yml`) to prove transactional outbox durability, crash recovery, and container filesystem isolation.

---

## Scenarios Covered (`scripts/chaos-test.sh`)

1. **`redis-queue` Outage During Mutation:**
   - Stops `redis-queue` (`docker compose stop redis-queue`), creates a task with an active webhook (`POST /api/v1/tasks`), and verifies HTTP `201 Created` succeeds while the event is durably persisted in PostgreSQL `outbox_events`.
   - Restarts `redis-queue` and verifies `OutboxRelay` + Asynq automatically recover and transition the event to `status = 'published'`.
2. **Sudden `SIGKILL` of `api` Container:**
   - Creates a task and immediately terminates `api` via `SIGKILL`.
   - Restarts `api` and verifies `/readyz` returns `200` and the outbox event finishes publishing with `webhook_deliveries` recorded.
3. **Bounded `tmpfs` Disk Saturation & Read-Only Rootfs:**
   - Verifies writes to `/app` fail (`read_only: true`), writes exceeding `64m` in `/tmp` hit `ENOSPC` without impacting the host disk, and `/readyz` remains `200` after cleanup.

---

## Recorded Test Runs

*(Run `./scripts/chaos-test.sh` against the production stack and paste the output below.)*
