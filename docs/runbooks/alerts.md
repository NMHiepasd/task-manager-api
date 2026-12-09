# Production Alerts Runbook

This runbook covers Alertmanager receiver configuration, alert verification, and triage procedures for every rule defined in [`deploy/prometheus/alerts.yml`](../../deploy/prometheus/alerts.yml).

---

## 1. Receiver Setup (`deploy/alertmanager/alertmanager.yml`)

Alertmanager reads the notification webhook URL from a mounted secret file (`/etc/alertmanager/secrets/slack_webhook_url`) so no secrets are ever stored in YAML or Git.

1. Create the secret file on the host (works with Slack Incoming Webhooks or Discord `/slack`-compatible webhook URLs):
   ```bash
   cp deploy/alertmanager/secrets/slack_webhook_url.example deploy/alertmanager/secrets/slack_webhook_url
   # Optional: dedicated channel for severity=critical (falls back to slack_webhook_url if omitted)
   cp deploy/alertmanager/secrets/slack_critical_webhook_url.example deploy/alertmanager/secrets/slack_critical_webhook_url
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

### `OffsiteBackupStale` (`critical`)
- **Meaning:** `time() - backup_last_offsite_success_timestamp_seconds > 100800` (28 hours) for 5m.
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml ps offsite-sync
  docker compose -f docker-compose.prod.yml logs --tail=100 offsite-sync
  ```
- **Remediate:** Verify network egress, `deploy/offsite-sync/secrets/rclone.conf` credentials, and remote bucket health; trigger manual sync: `docker compose -f docker-compose.prod.yml exec offsite-sync /usr/local/bin/sync.sh`.

### `OffsiteBackupMissing` (`warning`)
- **Meaning:** `backup_last_offsite_success_timestamp_seconds` has been absent for 15m (e.g., `offsite-sync` has never completed a sync since startup or `backup:9105/offsite` is unreachable).
- **Inspect:** Check `docker compose -f docker-compose.prod.yml logs offsite-sync` and Prometheus target `backup-offsite`.
- **Remediate:** Resolve initial `rclone` configuration/network issues and run `/usr/local/bin/sync.sh`.

### `StorageDeleteEnqueueFailed` (`warning`)
- **Meaning:** `storage_delete_enqueue_failures_total` increased, meaning `api` failed to enqueue an asynchronous `DistributeDeleteStorageObject` job to `redis-queue` during attachment cleanup or account deletion.
- **Inspect:** Check `api` logs for `"Failed to enqueue asynchronous storage object deletion"` (includes `source`, `storage_key`, `error`) and verify `redis-queue` health.
- **Remediate:** Restore `redis-queue` availability/memory headroom; manually delete any logged orphaned `storage_key` from MinIO if needed.

### `PendingObjectDeletionsStuck` (`critical`)
- **Meaning:** `pending_object_deletions_exhausted > 0` for 5m, meaning one or more MinIO object deletions queued during retention cleanup reached the maximum retry limit (`attempts >= 5`).
- **Inspect:** Query PostgreSQL `SELECT id, storage_key, attempts, last_error, created_at FROM pending_object_deletions WHERE attempts >= 5;` and check MinIO health/permissions.
- **Remediate:** Fix the underlying MinIO connectivity/permission issue, then either reset `attempts = 0, next_retry_at = NOW()` for automatic worker retry or remove the object manually and delete the row.

### `HostDiskUsageWarning` (`warning`) & `HostDiskUsageCritical` (`critical`)
- **Meaning:** Host filesystem usage (including mounts backing `pgdata_prod`, `backups_prod`, and `/var/lib/docker` logs) exceeds 80% for 5m (`warning`) or 90% for 2m (`critical`).
- **Inspect:**
  ```bash
  df -h
  docker system df
  du -sh /var/lib/docker/containers/* 2>/dev/null | sort -h | tail -n 10
  ```
- **Remediate:** Prune unused Docker images/build cache (`docker image prune -a`), verify log rotation (`max-size: 10m`, `max-file: 5`), check `BACKUP_RETENTION_COUNT`, or expand host disk volume.

### `HostInodeUsageWarning` (`warning`) & `HostInodeUsageCritical` (`critical`)
- **Meaning:** Host filesystem inode usage exceeds 80% (`warning`) or 90% (`critical`).
- **Inspect:** `df -i` and locate directories with excessive small files (`find /var/lib/docker -xdev -printf '%h\n' | sort | uniq -c | sort -rn | head`).
- **Remediate:** Clean up orphaned temporary files, Docker build cache, or excessive small attachment/snapshot files.

### `HostMemoryHigh` (`warning`) & `HostMemoryCritical` (`critical`)
- **Meaning:** Available host RAM dropped below 15% (`warning`, > 85% used) or 5% (`critical`, > 95% used).
- **Inspect:** `free -h`, `top`/`htop`, and `docker stats --no-stream`.
- **Remediate:** Identify memory-heavy containers or external host processes, check `mem_limit` caps in `docker-compose.prod.yml`, or upgrade host RAM.

### `ContainerRestartLoop` (`warning`)
- **Meaning:** A container restarted 3 or more times within 15m (`changes(container_start_time_seconds[15m]) >= 3`).
- **Inspect:**
  ```bash
  docker compose -f docker-compose.prod.yml ps
  docker compose -f docker-compose.prod.yml logs --tail=100 <service>
  ```
- **Remediate:** Fix failing startup dependencies, misconfigured env vars, or crash bugs shown in container logs.

### `ContainerOOMKilled` (`critical`)
- **Meaning:** Kernel OOM killer terminated a container (`increase(container_oom_events_total[5m]) > 0`).
- **Inspect:** `docker inspect <container> --format '{{.State.OOMKilled}} {{.State.ExitCode}}'` and `dmesg -T | grep -i oom`.
- **Remediate:** Increase the container's `mem_limit` in `.env` / `docker-compose.prod.yml` or investigate memory leaks (e.g., Go pprof / Redis `maxmemory`).

### `ContainerHighMemoryUsage` (`warning`)
- **Meaning:** Container working set memory exceeds 90% of its configured `mem_limit` for 5m.
- **Inspect:** `docker stats --no-stream` and Grafana container memory panel.
- **Remediate:** Tune application pool/buffer sizes or raise `mem_limit` before an OOM kill occurs.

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

```text
Date (UTC):  2026-12-06 16:26:49Z
Commit:      e51effb (with v1.2.3 B3 alertmanager.yml critical fallback & host dashboard)
Channel:     Discord (/slack webhook)
Result:      Dispatched both TestHostDiskWarning (severity=warning) and TestHostDiskCritical (severity=critical) via amtool; both notifications arrived on Discord with distinct titles/colors, and Grafana "Host & Containers Overview" dashboard displayed live node_exporter + cAdvisor metrics.
```
