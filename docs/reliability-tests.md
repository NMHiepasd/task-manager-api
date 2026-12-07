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

- **Date (UTC):** `2026-12-07 10:35:33Z`
- **Commit:** `1b1e731`
- **Target:** `https://localhost` (`docker-compose.prod.yml`)

```text
========================================================================
  TASK MANAGER API - FAULT INJECTION / CHAOS VERIFICATION
  Date:   2026-12-07 10:35:33Z
  Commit: 1b1e731
  Target: https://localhost
========================================================================
[1/3] Stopping redis-queue, creating task, and verifying outbox recovery... PASSED (while_down=processing -> recovered=published)
[2/3] Sending SIGKILL to api right after task creation and verifying recovery... PASSED (task=01a25012-d38b-72f2-be73-cf05e55e4120 -> published, webhook_deliveries=1)
[3/3] Simulating disk-full on bounded /tmp tmpfs and verifying isolation... PASSED (/app read-only enforced, 64m /tmp cap hit ENOSPC, /readyz=200)
========================================================================
  ALL FAULT-INJECTION CHECKS PASSED [3/3] (commit=1b1e731)
========================================================================
```
