# Configuration & Production Sizing Reference

This document details all environment variables, container resource limits, and digest-pinning conventions used by **Task Manager REST API**.

Copy [`.env.example`](../.env.example) to `.env` before starting:

```bash
cp .env.example .env
```

---

## 1. Application & Security Environment Variables

| Variable | Default Value | Description |
| :--- | :--- | :--- |
| `IMAGE_TAG` | *(required in prod)* | Container version tag (e.g. `1.2.3`). Enforced with `${IMAGE_TAG:?}` in `docker-compose.prod.yml` |
| `IMAGE_NAME` | `ghcr.io/nmhiepasd/task-manager-api` | Container registry repository |
| `APP_PORT` | `8080` | Server listening port |
| `APP_ENV` | `development` | Environment (`development`, `staging`, `production`) |
| `GIN_MODE` | `debug` | Gin operating mode (`debug`, `release`, `test`) |
| `LOG_LEVEL` | `info` | Structured log level (`debug`, `info`, `warn`, `error`) |
| `JWT_SECRET` | *(required)* | Secret key for signing access tokens (HMAC-SHA256) |
| `JWT_EXPIRATION` | `15m` | Lifetime of access tokens |
| `JWT_REFRESH_EXPIRATION` | `168h` (7 days) | Lifetime of refresh tokens |
| `TRUSTED_PROXIES` | `127.0.0.1,172.28.0.2` | Comma-separated trusted upstream proxy IPs/CIDRs |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:3000,http://localhost:5173` | Comma-separated allowed CORS origins |
| `RATE_LIMIT_AUTH_LIMIT` | `10` | Auth endpoint requests per window per client IP |
| `RATE_LIMIT_AUTH_WINDOW` | `1m` | Auth rate-limit window |
| `AUTH_LOCKOUT_THRESHOLD` | `5` | Consecutive failed login attempts before lockout |
| `AUTH_LOCKOUT_DURATION` | `15m` | Lockout duration |
| `AUTH_LOCKOUT_WINDOW` | `15m` | Sliding window for failed login attempts |
| `REQUEST_TIMEOUT` | `30s` | Maximum HTTP request processing timeout |
| `SERVER_READ_TIMEOUT` | `60s` | HTTP server socket read timeout |
| `SERVER_WRITE_TIMEOUT` | `60s` | HTTP server socket write timeout |

## 2. Database, Redis & Object Storage

| Variable | Default Value | Description |
| :--- | :--- | :--- |
| `APP_DB_USER` | `taskmgr_app` | Least-privilege non-superuser PostgreSQL runtime role for `api`/`worker` (ADR-0029) |
| `APP_DB_PASSWORD` | `taskmgr_app_dev` *(required in prod)* | Password for `taskmgr_app` (provisioned by `deploy/postgres/init-roles.sh` / `make db-roles`) |
| `DB_URL` | `postgres://taskmgr_app:taskmgr_app_dev@localhost:5432/task_manager?sslmode=disable` | Runtime PostgreSQL connection string for `api`/`worker` (least-privilege role) |
| `MIGRATE_DB_URL` | `postgres://postgres:postgres@localhost:5432/task_manager?sslmode=disable` | Schema owner / migration PostgreSQL connection string (used by `migrate` and `Makefile`) |
| `DB_MAX_CONNS` | `25` | Maximum active DB connections |
| `DB_MIN_CONNS` | `5` | Minimum idle DB connections |
| `DB_MAX_CONN_LIFETIME` | `1h` | Maximum connection reuse duration |
| `DB_MAX_CONN_IDLE_TIME` | `30m` | Maximum connection idle duration |
| `REDIS_URL` | `redis://localhost:6379/0` | Redis URL for Asynq queues (`redis-queue` in prod, `noeviction` + AOF) |
| `REDIS_QUEUE_MAXMEMORY` | `256mb` | `redis-queue` memory limit |
| `CACHE_REDIS_URL` | *(defaults to `REDIS_URL`)* | Dedicated Redis URL for cache and rate limiter (`redis-cache` in prod) |
| `CACHE_REDIS_PASSWORD` | *(required in prod)* | Password for `redis-cache` |
| `REDIS_CACHE_MAXMEMORY` | `128mb` | `redis-cache` memory limit (`allkeys-lru`, no persistence) |
| `ALLOW_SHARED_REDIS` | `false` | Allow `CACHE_REDIS_URL == REDIS_URL` in production (not recommended) |
| `S3_ENDPOINT` | `localhost:9000` | S3 / MinIO endpoint for attachments |
| `S3_BUCKET_NAME` | `task-attachments` | Object storage bucket name |
| `MAX_UPLOAD_SIZE_MB` | `10` | Maximum file upload size in MB |

## 3. Workers, Outbox & Webhooks

| Variable | Default Value | Description |
| :--- | :--- | :--- |
| `WORKER_ENABLED` | `true` | Enable Asynq background worker process |
| `CLEANUP_CRON_SCHEDULE` | `@every 6h` | Cadence for token, idempotency, outbox (7d), and ADR-0025 retention cleanup |
| `OUTBOX_RELAY_ENABLED` | `true` | Enable Transactional Outbox relay poller |
| `OUTBOX_POLL_INTERVAL` | `1s` | Polling interval for outbox relay worker |
| `OUTBOX_BATCH_SIZE` | `50` | Maximum number of outbox events claimed per batch |
| `OUTBOX_LEASE_SECONDS` | `120` | Lease timeout in seconds before stale `processing` outbox events are reclaimed |
| `RETENTION_WEBHOOK_DELIVERIES_DAYS` | `30` | Retention window in days for `webhook_deliveries` (ADR-0025) |
| `RETENTION_SOFT_DELETE_DAYS` | `30` | Grace period in days before hard-purging soft-deleted `tasks` and `projects` (ADR-0025) |
| `RETENTION_AUDIT_LOGS_DAYS` | `90` | Retention window in days for `audit_logs` (ADR-0025) |
| `RETENTION_BATCH_SIZE` | `1000` | Maximum rows deleted per batch in the retention cleanup job |
| `ALLOW_LOCAL_WEBHOOKS` | `false` | Allow webhook delivery to loopback/private IPs (testing only) |
| `WEBHOOK_MAX_RETRY` | `6` | Maximum retry attempts for failed webhook deliveries |
| `WEBHOOK_ENCRYPTION_KEYS` | *(required in non-test)* | Comma-separated AES-256 key ring (`id1:<key1>,id2:<key2>`) |
| `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID` | *(required with key ring)* | Active key ID in `WEBHOOK_ENCRYPTION_KEYS` |
| `WEBHOOK_ALLOW_LEGACY_PLAINTEXT` | `false` | Allow legacy unencrypted plaintext webhook secrets |

## 4. Backup, Off-Site Sync & Monitoring

| Variable | Default Value | Description |
| :--- | :--- | :--- |
| `BACKUP_DB_USER` | `backup_ro` | Least-privilege read-only PostgreSQL role for `pg_dump` |
| `BACKUP_DB_PASSWORD` | *(required in prod)* | Password for `backup_ro` |
| `BACKUP_S3_ACCESS_KEY` | `backup_s3_ro` | Least-privilege read-only MinIO user/service account for `backup` |
| `BACKUP_S3_SECRET_KEY` | *(required in prod)* | Secret key for `backup_s3_ro` |
| `BACKUP_AGE_RECIPIENT` | *(required in prod)* | `age` public key (`age1...`) for client-side backup encryption |
| `BACKUP_ALLOW_UNENCRYPTED` | `false` | Override guard to permit unencrypted `.dump` (unsafe in prod) |
| `BACKUP_CRON` | `0 2 * * *` | Daily backup schedule (UTC) |
| `BACKUP_RETENTION_COUNT` | `7` | Local backup retention count |
| `BACKUP_MAX_AGE_HOURS` | `26` | Max age of `last_success` before `backup` becomes unhealthy |
| `RCLONE_REMOTE` | `offsite:task-manager-backups` | Target remote in `deploy/offsite-sync/secrets/rclone.conf` |
| `BACKUP_OFFSITE_CRON` | `30 2 * * *` | Daily off-site `rclone copy` schedule (UTC) |
| `BACKUP_OFFSITE_PRUNE_CRON` | `0 4 * * 0` | Weekly remote retention prune schedule |
| `BACKUP_REMOTE_RETENTION_DAYS` | `30` | Remote object age threshold (`0` to rely on Bucket Object Lock) |
| `BACKUP_OFFSITE_MAX_AGE_HOURS` | `28` | Max age of `last_offsite_success` before `offsite-sync` becomes unhealthy |
| `GRAFANA_ADMIN_USER` | `admin` | Grafana admin username (`docker-compose.monitoring.yml`) |
| `GRAFANA_ADMIN_PASSWORD` | *(required with monitoring)* | Grafana admin password |
| `GRAFANA_PORT` | `3001` | Localhost-bound Grafana port (`127.0.0.1:3001`) |
| `OTEL_SERVICE_NAME` | `task-manager-api` | OpenTelemetry `service.name` resource attribute (ADR-0031) |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | *(empty — noop)* | OTLP/HTTP collector endpoint (e.g. `http://jaeger:4318`); empty disables tracing with zero network I/O |
| `OTEL_TRACES_SAMPLER_ARG` | `0.1` | Sampling ratio in `[0, 1]` for `parentbased_traceidratio` sampler (`1.0` in `docker-compose.tracing.yml`) |
| `JAEGER_UI_PORT` | `16686` | Localhost-bound Jaeger UI port in `docker-compose.tracing.yml` (`127.0.0.1:16686`) |
| `JAEGER_MEMORY_MAX_TRACES` | `10000` | In-memory trace cap for local Jaeger all-in-one container |

---

## 5. Production Resource Sizing & Digest Pinning

All container images across [`Dockerfile`](../Dockerfile), [`docker-compose.yml`](../docker-compose.yml), [`docker-compose.prod.yml`](../docker-compose.prod.yml), [`docker-compose.monitoring.yml`](../docker-compose.monitoring.yml), and [`docker-compose.tracing.yml`](../docker-compose.tracing.yml) are pinned to immutable SHA-256 digests (`image:tag@sha256:...`).

Default single-node resource caps in `docker-compose.prod.yml` / `docker-compose.monitoring.yml`:
- `caddy`: `128m` / `0.50` CPU
- `api`: `512m` / `1.00` CPU (`read_only: true`, `cap_drop: [ALL]`)
- `db`: `1024m` / `1.00` CPU
- `redis-queue`: `384m` / `0.50` CPU (`noeviction` + AOF)
- `redis-cache`: `192m` / `0.25` CPU (`allkeys-lru`)
- `minio`: `512m` / `0.50` CPU
- `backup` & `offsite-sync`: `256m` / `0.50` CPU each (`read_only: true`, `cap_drop: [ALL]`)
- `node-exporter`: `64m` / `0.25` CPU; `cadvisor`: `192m` / `0.50` CPU
