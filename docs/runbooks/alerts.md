# Production Alerts Runbook

This runbook covers Alertmanager receiver configuration, alert verification, and triage procedures for every rule defined in [`deploy/prometheus/alerts.yml`](../../deploy/prometheus/alerts.yml).

---

## 1. Receiver Setup (`deploy/alertmanager/alertmanager.yml`)

Alertmanager reads the notification webhook URL from a mounted secret file (`/etc/alertmanager/secrets/slack_webhook_url`) so no secrets are ever stored in YAML or Git.

1. Create the secret file on the host (works with Slack Incoming Webhooks or Discord `/slack`-compatible webhook URLs):
   ```bash
   cp deploy/alertmanager/secrets/slack_webhook_url.example deploy/alertmanager/secrets/slack_webhook_url
   # Replace contents with your real webhook URL (single line, no trailing spaces)
   ```
   *(If you prefer Telegram or SMTP email, replace `slack_configs` in `deploy/alertmanager/alertmanager.yml` with `telegram_configs` using `bot_token_file` or `email_configs` using `auth_password_file`.)*
2. Validate config and restart Alertmanager:
   ```bash
   docker compose -f docker-compose.prod.yml -f docker-compose.monitoring.yml restart alertmanager
   ```

---

## 2. Alert Reference & Triage

### `APIDown` (`critical`)
- **Meaning:** Prometheus cannot scrape `api:8080/metrics` (`up{job="task-manager-api"} == 0`) for > 30s.
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml ps api
  docker compose -f docker-compose.prod.yml logs --tail=100 api
  ```
- **Remediate:** Check for OOMKills (`docker inspect`), DB/Redis connectivity errors, or invalid env config; restart with `docker compose -f docker-compose.prod.yml up -d api`.

### `HighHTTPErrorRate` (`critical`)
- **Meaning:** HTTP 5xx responses exceed 5% of total traffic over 1m.
- **Inspect:** Check API logs (`level=ERROR`) and PostgreSQL/MinIO/Redis health (`docker compose -f docker-compose.prod.yml ps`).
- **Remediate:** Roll back recent deploy if regression, or restore failing downstream dependency.

### `HighLatencyP95` (`warning`)
- **Meaning:** 95th percentile HTTP latency exceeds 200ms over 1m.
- **Inspect:** Check Grafana p95 panel, DB pool utilization, and slow PostgreSQL queries (`pg_stat_activity`).
- **Remediate:** Identify slow endpoints/queries, verify `DB_MAX_CONNS`, or check CPU/memory saturation via `docker stats`.

### `PostgresPoolNearExhaustion` (`warning`)
- **Meaning:** API `pgxpool` acquired connections exceed 80% of `DB_MAX_CONNS` for 1m.
- **Inspect:** Check `taskmanager_db_pool_acquired_conns` vs `taskmanager_db_pool_max_conns` and long-running transactions in Postgres.
- **Remediate:** Terminate stuck queries, tune `DB_STATEMENT_TIMEOUT`, or increase `DB_MAX_CONNS` within Postgres `max_connections`.

### `PostgresServerConnectionsNearMax` (`warning`)
- **Meaning:** Total PostgreSQL connections (`pg_stat_activity_count`) exceed 80% of `pg_settings_max_connections` for 1m.
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml exec db psql -U postgres -d task_manager -c "SELECT state, count(*) FROM pg_stat_activity GROUP BY state;"
  ```
- **Remediate:** Close idle/leaked connections from external tools or adjust connection limits.

### `OutboxOldestPendingTooOld` (`warning`)
- **Meaning:** The oldest `pending` row in `outbox_events` has waited > 60s (`outbox_oldest_pending_age_seconds > 60`).
- **Inspect:** Check API worker logs for outbox relay errors and verify `redis-queue` health.
- **Remediate:** Ensure `OUTBOX_RELAY_ENABLED=true` and `redis-queue` is reachable and not full (`noeviction`).

### `OutboxFailedEventsDetected` (`critical`)
- **Meaning:** One or more `outbox_events` rows exhausted retries and moved to `status = 'failed'`.
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml exec db psql -U postgres -d task_manager -c "SELECT id, event_type, retry_count, last_error FROM outbox_events WHERE status='failed' ORDER BY created_at DESC LIMIT 20;"
  ```
- **Remediate:** Fix the underlying cause (e.g. missing `WEBHOOK_ENCRYPTION_KEYS` or invalid payload) and requeue/reset status if appropriate.

### `RedisQueueEvictionDetected` (`critical`)
- **Meaning:** `redis-queue` evicted keys (`redis_evicted_keys_total` increased), which risks dropping Asynq jobs.
- **Inspect:** Check `CONFIG GET maxmemory-policy` (must be `noeviction`) and `INFO memory` on `redis-queue`.
- **Remediate:** Enforce `noeviction` and increase `REDIS_QUEUE_MAXMEMORY` (and container `mem_limit`).

### `RedisHighMemoryUsage` (`warning`)
- **Meaning:** `redis-queue` or `redis-cache` memory usage exceeds 80% of configured `maxmemory` for 2m.
- **Inspect:** Check `redis-cli INFO memory` and Asynq queue depth.
- **Remediate:** For `redis-queue`, clear stuck/archived jobs or raise `REDIS_QUEUE_MAXMEMORY`; for `redis-cache`, `allkeys-lru` will evict automatically, or raise `REDIS_CACHE_MAXMEMORY`.

### `AsynqQueueBacklogHigh` (`warning`)
- **Meaning:** Total queued/retry Asynq items on `redis-queue` exceed 100 for 2m.
- **Inspect:** Check API worker logs for slow webhook receivers or high retry rates.
- **Remediate:** Increase `WORKER_CONCURRENCY` or identify failing/slow webhook endpoints.

### `BackupStale` (`critical`)
- **Meaning:** `time() - backup_last_success_timestamp_seconds > 93600` (26 hours) for 5m.
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml ps backup
  docker compose -f docker-compose.prod.yml logs --tail=100 backup
  ```
- **Remediate:** Fix DB/MinIO backup error shown in logs and trigger a manual run: `docker compose -f docker-compose.prod.yml exec backup /usr/local/bin/run-backup.sh`.

---

## 3. Live Alert Verification Evidence

To test real alert delivery:
1. Ensure `deploy/alertmanager/secrets/slack_webhook_url` contains your real webhook URL.
2. Stop the API container temporarily: `docker compose -f docker-compose.prod.yml stop api`
3. Wait ~45–60s for `APIDown` to fire and confirm the notification arrives on your channel.
4. Restore the API: `docker compose -f docker-compose.prod.yml start api` and confirm the `[RESOLVED]` notification arrives.

### Recorded Test Alert

```text
Date (UTC):  2026-12-04 09:04:46Z
Commit:      39f31a0 (with alertmanager.yml title_link="" Discord /slack fix)
Channel:     Discord (/slack webhook)
Result:      APIDown entered firing when api stopped; Alertmanager dispatched notification to Discord with 0 delivery errors; api restarted and /readyz recovered 200.
```
