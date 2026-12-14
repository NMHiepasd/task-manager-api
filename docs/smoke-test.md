# Production Deployment Smoke Test Guide & Verification Log

This document outlines the standard operating procedure (SOP) for executing end-to-end smoke tests against the production container stack (`docker-compose.prod.yml`), verifying core security controls, data persistence, and API lifecycle operations from clean volumes.

---

## 1. Prerequisites & Clean Boot Procedure

To guarantee tests run against clean, non-polluted state, always purge all existing volumes before running the smoke test suite.

### Step 1: Clean Up Previous Volumes
```bash
docker compose -f docker-compose.prod.yml down -v
```

### Step 2: Configure Production Environment Variables
Ensure required production environment variables are present in `.env` or exported in your shell session:
```bash
# Minimum required production environment variables
export DB_PASSWORD="production-db-secure-password"
export REDIS_PASSWORD="production-redis-secure-password"
export JWT_SECRET="production-jwt-signing-key-32-chars-minimum!!"
export S3_SECRET_KEY="production-minio-s3-secret-key-32-chars!!"
export DOMAIN="localhost"
export HTTP_PORT="80"
```

### Step 3: Boot Production Containers
```bash
docker compose -f docker-compose.prod.yml up -d --build
```

Wait ~10 seconds for Caddy reverse proxy, PostgreSQL schema migrations, Redis, MinIO, and API health probes to stabilize. Verify running containers:
```bash
docker compose -f docker-compose.prod.yml ps
```

---

## 2. Test Execution

The smoke test suite is available in both POSIX Bash (`scripts/smoke-prod.sh`) and native Windows PowerShell (`scripts/smoke-prod.ps1`).

### Running via Bash (Linux / macOS / Git Bash / WSL):
```bash
bash scripts/smoke-prod.sh
```

### Running via PowerShell (Windows):
```powershell
.\scripts\smoke-prod.ps1
```

*(Optional: Pass a custom target URL via `BASE_URL="http://your-domain.com" bash scripts/smoke-prod.sh` or `.\scripts\smoke-prod.ps1 -BaseUrl "http://your-domain.com"`)*

---

## 3. Test Coverage Matrix

| Test Step | Target Endpoint / Action | Expected Result |
| :--- | :--- | :--- |
| **1. Readiness Probe** | `GET /readyz` | HTTP `200 OK`, checks DB pool & Redis connectivity |
| **2. Caddy Public Shielding** | `GET /metrics`, `/swagger/*`, `/debug/pprof/*` | HTTP `403 Forbidden` (public access blocked) |
| **3. Auth Lifecycle** | `POST /api/v1/auth/register`, `/login`, `GET /me` | HTTP `201` registration, HTTP `200` login & JWT verification |
| **4. Task & Attachment Upload** | `POST /api/v1/tasks`, `POST /tasks/:id/attachments` | HTTP `201` task created, HTTP `201` file uploaded to MinIO |
| **5. Presigned Download & Route Narrowing** | `GET /tasks/:id/attachments/:attId/presigned`, direct `GET`, and `PUT`/`DELETE` to `/{bucket}/*` | HTTP `200` presigned download; HTTP `405 Method Not Allowed` (or `403`) for public `PUT`/`DELETE` direct to MinIO (Task G2 hardening) |
| **6. Anti-SSRF Protection** | `POST /api/v1/webhooks` with loopback/private/metadata URLs | HTTP `422 Unprocessable Entity` / `400` (blocked) |
| **7. Webhook Delivery & Replay Tolerance** | `POST /api/v1/webhooks` with target URL, live delivery verification with `pkg/webhook.VerifyV2`, and replay test beyond tolerance window | HTTP `201` webhook registered; receiver verifies `X-Webhook-Id`, `X-Webhook-Timestamp`, and `v1=` signature; re-sent request after tolerance (>5m) rejected with HTTP `401 Unauthorized` (Task G3b) |
| **8. Account Lockout & Admin Unlock** | 5 failed logins + 1 valid-password login on locked account, auto-bootstraps an admin via `/app/tool create-admin` in the `api` container (or uses `ADMIN_TOKEN`), calls `POST /api/v1/admin/users/:id/unlock`, and re-logs in | Uniform HTTP `401` on all failed/locked login attempts (ADR-0022); `200 OK` unlock & relogin `200 OK` without manual env vars |
| **9. Webhook Secret at Rest** | Query `webhooks.secret` in PostgreSQL for registered webhook | Ciphertext starts with `enc:v1:` |
| **10. Two-Replica Outbox Deduplication** | Scale `api` to 2 (`--scale api=2`), create task, inspect `outbox_events` & `webhook_deliveries` | Outbox event transitions to `published` and exactly `1` webhook delivery is recorded |
| **11. Rate Limit Isolation & Anti-Spoofing** | `POST /api/v1/auth/login` burst from Source A, spoofed `X-Forwarded-For`, and probe from Source B | HTTP `429 Too Many Requests` on Source A; HTTP `429` maintained when client attempts to spoof `X-Forwarded-For` (header ignored by proxy); HTTP `200`/`400`/`401` (not `429`) for Source B with different client IP |
| **12. Redis Queue & Cache Policies** | `CONFIG GET maxmemory-policy` and `appendonly` on `redis-queue` and `redis-cache` | `redis-queue`: `noeviction` + `appendonly=yes`; `redis-cache`: `allkeys-lru` + `appendonly=no` |
| **13. API Read-Only Root Filesystem** | Attempt `touch /app/readonly_smoke_test` inside `api` container | Write rejected (read-only rootfs enforced) |
| **14. PostgreSQL Restore Drill** | Copy latest `.dump` + `.sha256` from `backup` container and run ephemeral `pg_restore` drill | SHA-256 checksum matches, `pg_restore` succeeds, `schema_migrations.dirty` is `false` |
| **15. Prometheus Targets & `APIDown` Alert** | Query `/api/v1/targets`, stop `api` container, poll `/api/v1/rules?type=alert`, then restart `api` | `task-manager-api` target `up`; `APIDown` alert enters `pending`/`firing` when `api` stopped; `/readyz` recovers `200 OK` |

---

## 4. Execution Evidence & Actual Output Log

### 4.1 Run Record: v1.2.4 Release Candidate Smoke Test

* **Date:** `2026-12-10 08:43:22Z`
* **Git Commit:** `56899f6` (Release Candidate)
* **Environment:** Local Docker Compose (`docker-compose.prod.yml` + `docker-compose.monitoring.yml`, Windows 11, Docker `29.10.1`, `age v1.4.0`, `rclone 1.69.1`)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.ps1`, strict `/app/create-admin` lockout unlock check without `ADMIN_TOKEN` fallback warning)
* **Result:** `ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [15/15 PASSED]`
* **Companion Drills on `56899f6`:** Encrypted PostgreSQL `.dump.age` restore (`2.6M`, `101,042` tasks, migration `15`, `0s` decrypt + `5s` restore) and encrypted MinIO `.tar.gz.age` local remote drill (`4.0K` archive / `33K` extracted, `2s` download + `0s` decrypt + `1s` mirror, SHA-256 match) recorded in [`docs/runbooks/restore-drill-log.md`](runbooks/restore-drill-log.md).

### 4.2 Historical Run Record: v1.2.3 Release Candidate Smoke Test

* **Date:** `2026-12-07 06:03:02Z`
* **Git Commit:** `e258f8d` (Release Candidate)
* **Environment:** `docker-compose.prod.yml` + `docker-compose.monitoring.yml` (`IMAGE_TAG=1.2.3-rc`, encrypted `.dump.age` restore drill + `offsite-sync` metric + `node-exporter`/`cadvisor` targets + host alert rules)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.ps1`)
* **Result:** `ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [15/15 PASSED]`

### 4.2 Historical Run Record: v1.2.2 Release Candidate Smoke Test

* **Date:** `2026-12-04 05:33:59Z`
* **Git Commit:** `38e09e4` (Release Candidate)
* **Environment:** `docker-compose.prod.yml` + `docker-compose.monitoring.yml` (`IMAGE_TAG=1.2.2-rc`)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.ps1`)

```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST (POWERSHELL)
  Date:       2026-12-04 05:33:59Z
  Commit:     38e09e4
  Target URL: https://localhost
========================================================================

[1/15] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/15] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403, /grafana: 403)
[3/15] Testing user registration and authentication... PASSED (Registered smoke_1796362439@example.com, JWT verified)
[4/15] Creating task and uploading file attachment... PASSED (Task 01a23f8b-9337-7c4b-abbc-6302f9a416c5, Attachment 57a74801-b257-426f-9527-1d07df0fe5fe)
[5/15] Generating presigned URL and verifying download... PASSED (Presigned download verified & PUT/DELETE rejected with 405/403)
[6/15] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/15] Testing Webhook registration, V2 delivery & replay tolerance... PASSED (Webhook ID: e8d3cff2-7e02-45eb-b207-c2258d3ed31b, V2 delivery verified, replay attack rejected after tolerance)
[8/15] Testing account lockout (uniform 401) & admin unlock... PASSED (lockout 401 + admin unlock + relogin 200 verified)
[9/15] Verifying webhook secret in DB uses enc:v1: ciphertext... PASSED (DB secret prefixed with enc:v1:)
[10/15] Verifying 2-replica API outbox deduplication (--scale api=2)... PASSED (2 API replicas running, 1 outbox event -> exactly 1 webhook delivery)
[11/15] Testing rate limit isolation by Client IP & anti-spoofing... PASSED (Source A: 429, Spoof blocked: 429, Source B isolated: verified (Source B got HTTP 401))
[12/15] Verifying redis-queue and redis-cache policies... PASSED (redis-queue: noeviction+AOF, redis-cache: allkeys-lru+no-AOF)
[13/15] Verifying API container root filesystem is read-only... PASSED (write to /app rejected)
[14/15] Running PostgreSQL backup restore drill... PASSED (task_manager_backup_20261204_034158Z.dump restored & verified)
[15/15] Verifying Prometheus targets UP & APIDown alert pending on API stop... PASSED (target UP, APIDown=pending on stop, /readyz recovered)

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [15/15 PASSED]
  Date:    2026-12-04 05:33:59Z
  Commit:  38e09e4
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

### 4.2 Historical Run Record: v1.1.1 Release Candidate Smoke Test

* **Date:** `2026-11-22 12:50:04Z`
* **Git Commit:** `6da67f3` (Release Candidate)
* **Environment:** `docker-compose.prod.yml` (clean volumes)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.sh` & `scripts/smoke-prod.ps1`)

#### 1. POSIX Bash Run Output (`bash scripts/smoke-prod.sh`):
```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST
  Date:       2026-11-22 12:50:04Z
  Commit:     6da67f3
  Target URL: https://localhost
========================================================================

[1/8] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/8] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403)
[3/8] Testing user registration and authentication... PASSED (Registered smoke_1795351804@example.com, JWT verified)
[4/8] Creating task and uploading file attachment... PASSED (Task 01a2034e-7fa0-7e4c-8da9-bacbfa960993, Attachment 93606220-f22c-4ac4-8aeb-8d75075ace9f)
[5/8] Generating presigned URL and verifying download... PASSED (Presigned download verified & PUT/DELETE rejected with 405/403)
[6/8] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/8] Testing Webhook registration, V2 delivery & replay tolerance... PASSED (Webhook ID: a2c0e22f-4e99-4478-91b0-8147002c7b03 registered, see docs/smoke-test.md for receiver setup)
[8/8] Testing rate limit isolation by Client IP & anti-spoofing... PASSED (Source A throttled: 429, Spoof blocked: 429; see docs/smoke-test.md for 2-machine SOP)

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [8/8 PASSED]
  Date:    2026-11-22 12:50:04Z
  Commit:  6da67f3
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

#### 2. Native Windows PowerShell Run Output (`.\scripts\smoke-prod.ps1`):
```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST (POWERSHELL)
  Date:       2026-11-22 12:49:33Z
  Commit:     6da67f3
  Target URL: https://localhost
========================================================================

[1/8] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/8] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403)
[3/8] Testing user registration and authentication... PASSED (Registered smoke_1795351773@example.com, JWT verified)
[4/8] Creating task and uploading file attachment... PASSED (Task 01a2034e-082a-734a-9254-2179ecaa84e9, Attachment ee2f2c90-5803-4fab-9b8e-ef14ac4effea)
[5/8] Generating presigned URL and verifying download... PASSED (Presigned download verified & PUT/DELETE rejected with 405/403)
[6/8] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/8] Testing Webhook registration, V2 delivery & replay tolerance... PASSED (Webhook ID: 34923a07-d150-4565-8fbe-04439a9a5462, V2 delivery verified, replay attack rejected after tolerance)
[8/8] Testing rate limit isolation by Client IP & anti-spoofing... PASSED (Source A: 429, Spoof blocked: 429, Source B isolated: verified (Source B got HTTP 401))

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [8/8 PASSED]
  Date:    2026-11-22 12:49:33Z
  Commit:  6da67f3
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

### 4.2 Historical Run Records (v1.1.0 Release - Commit 4de7e5d)

* **Date:** `2026-11-17 16:51:50Z`
* **Git Commit:** `4de7e5d`
* **Environment:** `docker-compose.prod.yml` (clean volumes)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.sh` & `scripts/smoke-prod.ps1`)

#### 1. POSIX Bash Run Output (`bash scripts/smoke-prod.sh`):
```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST
  Date:       2026-11-17 16:51:47Z
  Commit:     4de7e5d
  Target URL: https://localhost
========================================================================

[1/8] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/8] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403)
[3/8] Testing user registration and authentication... PASSED (Registered smoke_1794934307@example.com, JWT verified)
[4/8] Creating task and uploading file attachment... PASSED (Task 01a1ea6b-fd22-79c8-9cef-b14bea954c18, Attachment 2d491323-d094-4914-9909-5fb572628094)
[5/8] Generating presigned URL and verifying download... PASSED (Presigned download verified)
[6/8] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/8] Testing Webhook registration and HMAC-SHA256 signature logic... PASSED (Webhook ID: c5a90c15-febd-4957-b502-7551d9fe40c5, Signature computed: f7b51ac41d546d7e...)
[8/8] Testing authentication rate limiter burst handling... PASSED (HTTP 429 Too Many Requests received on burst)

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [8/8 PASSED]
  Date:    2026-11-17 16:51:47Z
  Commit:  4de7e5d
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

#### 2. Native Windows PowerShell Run Output (`.\scripts\smoke-prod.ps1`):
```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST (POWERSHELL)
  Date:       2026-11-17 16:50:28Z
  Commit:     4de7e5d
  Target URL: https://localhost
========================================================================

[1/8] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/8] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403)
[3/8] Testing user registration and authentication... PASSED (Registered smoke_1794934228@example.com, JWT verified)
[4/8] Creating task and uploading file attachment... PASSED (Task 01a1ea6a-ca63-76c1-83e3-7343322337cb, Attachment e86af3d9-3a06-4287-9f18-7f15e1bb0b1c)
[5/8] Generating presigned URL and verifying download... PASSED (Presigned download verified)
[6/8] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/8] Testing Webhook registration and HMAC-SHA256 signature logic... PASSED (Webhook ID: b554829a-2d4f-4f5d-9064-2f9772c0c11e, Signature computed: 3ea5a6c74b99eb29...)
[8/8] Testing authentication rate limiter burst handling... PASSED (HTTP 429 Too Many Requests received on burst)

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [8/8 PASSED]
  Date:    2026-11-17 16:50:28Z
  Commit:  4de7e5d
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [8/8 PASSED]
  Date:    2026-11-17 16:26:00Z
  Commit:  3477bdf
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

### 4.2 Run Record: v1.2.1 Release Candidate Smoke Test

* **Date:** `2026-11-29 07:30:41Z`
* **Git Commit:** `d0a3c78` (Release Candidate)
* **Environment:** `docker-compose.prod.yml` (`--scale api=2`, clean volumes)
* **Operator:** Automated Smoke Test Suite (`scripts/smoke-prod.ps1`)

```text
========================================================================
  TASK MANAGER API - PRODUCTION SMOKE TEST (POWERSHELL)
  Date:       2026-11-29 07:30:41Z
  Commit:     d0a3c78
  Target URL: https://localhost
========================================================================

[1/11] Checking service readiness (/readyz)... PASSED (HTTP 200, status: ready)
[2/11] Verifying Caddy blocks public /metrics and /swagger... PASSED (/metrics: 403, /swagger: 403, /debug/pprof: 403)
[3/11] Testing user registration and authentication... PASSED (Registered smoke_1795937441@example.com, JWT verified)
[4/11] Creating task and uploading file attachment... PASSED (Task 01a22636-9c2f-74e1-aa48-276004b1a0a1, Attachment bbe9b3c4-0390-474a-a165-2e4912ad68bf)
[5/11] Generating presigned URL and verifying download... PASSED (Presigned download verified & PUT/DELETE rejected with 405/403)
[6/11] Verifying Webhook Anti-SSRF protections... PASSED (127.0.0.1, 169.254.x, 10.x all rejected with HTTP 422/400)
[7/11] Testing Webhook registration, V2 delivery & replay tolerance... PASSED (Webhook ID: c109c52a-f033-424d-b3ae-660c21a0c353, V2 delivery verified, replay attack rejected after tolerance)
[8/11] Testing account lockout (uniform 401) & admin unlock... PASSED (lockout 401 verified; set ADMIN_TOKEN to also verify admin unlock)
[9/11] Verifying webhook secret in DB uses enc:v1: ciphertext... PASSED (DB secret prefixed with enc:v1:)
[10/11] Verifying 2-replica API outbox deduplication (--scale api=2)... PASSED (2 API replicas running, 1 outbox event -> exactly 1 webhook delivery)
[11/11] Testing rate limit isolation by Client IP & anti-spoofing... PASSED (Source A: 429, Spoof blocked: 429, Source B isolated: verified (Source B got HTTP 401))

========================================================================
  ALL SMOKE TESTS COMPLETED SUCCESSFULLY! [11/11 PASSED]
  Date:    2026-11-29 07:30:41Z
  Commit:  d0a3c78
  Result:  SUCCESS - STACK FULLY FUNCTIONAL AND SECURED
========================================================================
```

---

## 5. Client IP Rate Limiter Isolation & Anti-Spoofing SOP (Task G3a)

### 5.1 Architecture & Threat Model
In earlier versions, reverse proxies could mistakenly share a single rate limiter bucket across all clients if `X-Forwarded-For` was untrusted or unconfigured, causing one user's burst traffic to throttle all other legitimate users.

The production configuration ensures strict client IP isolation:
1. **Reverse Proxy Layer (Caddy):**
   ```caddy
   reverse_proxy api:8080 {
       header_up X-Real-IP {remote_host}
       header_up X-Forwarded-For {remote_host}
       header_up X-Forwarded-Proto {scheme}
   }
   ```
   Caddy overwrites any client-supplied `X-Forwarded-For` or `X-Real-IP` with `{remote_host}` (the actual socket IP of the connecting client).
2. **Application Layer (Gin):**
   Gin is configured with `router.SetTrustedProxies([]string{"127.0.0.1", "172.28.0.2"})` where `172.28.0.2` is Caddy's fixed container IP on `task_network_prod`.
   Because Caddy is the only trusted proxy, Gin extracts the client IP set by Caddy and ignores any upstream spoofed values.
3. **Redis Rate Limiting Key:**
   Keys are partitioned by IP: `ratelimit:auth:<client_ip>` and `ratelimit:api:<client_ip>`.

### 5.2 Automated Verification
Both `scripts/smoke-prod.sh` and `scripts/smoke-prod.ps1` enforce identical PASS/FAIL criteria in Step `[11/11]`:
1. **Source A Throttling:** Sends 25 burst login attempts until HTTP `429 Too Many Requests` is returned (fails if 429 is not triggered).
2. **Anti-Spoofing Test:** Source A immediately re-sends a login request with a forged header `X-Forwarded-For: 203.0.113.195`. The proxy strips/overwrites this header, the request maps to Source A's throttled bucket, and HTTP `429` is maintained (fails if any non-429 status is returned).
3. **Source B Isolation:** When Docker and `task_network_prod` are available, an ephemeral container attached to `task_network_prod` sends a request from a distinct IP (`172.28.x.x`). The request must succeed past rate limiting (HTTP `401`/`400`, NOT `429` and NOT `000`); if Source B receives `429` or fails to connect (`000`), both scripts immediately **FAIL**.

### 5.3 Manual Two-Machine Verification Procedure
If running the smoke test against a remote host or in an environment without Docker container spawning capability:

1. **On Machine A (IP: `192.168.1.50`):**
   Execute rapid curl requests to trigger rate limiting:
   ```bash
   for i in $(seq 1 20); do
       curl -sk -o /dev/null -w "%{http_code}\n" -X POST "https://<TARGET_HOST>/api/v1/auth/login" \
           -H "Content-Type: application/json" \
           -d '{"email":"test@example.com","password":"wrong"}'
   done
   ```
   Confirm HTTP `429` is returned after request 10.

2. **On Machine B (IP: `192.168.1.51` or 4G/cellular mobile network):**
   Immediately execute a single login probe:
   ```bash
   curl -sk -o /dev/null -w "%{http_code}\n" -X POST "https://<TARGET_HOST>/api/v1/auth/login" \
       -H "Content-Type: application/json" \
       -d '{"email":"test@example.com","password":"wrong"}'
   ```
   **Expected Result:** Machine B receives HTTP `401 Unauthorized` (or `400`), proving Machine A's throttle did not affect Machine B.

---

## 6. Webhook Delivery, V2 Signature & Anti-Replay SOP (Task G3b)

### 6.1 SSRF Guard & Testing Architecture
To prevent Server-Side Request Forgery (SSRF), the API rejects webhook target URLs pointing to localhost, private RFC1918 ranges, and cloud metadata endpoints (`pkg/webhook.ValidateURL`).

Two testing strategies are provided:
1. **Option (a) - Public Receiver via `SMOKE_WEBHOOK_URL` (Recommended for Prod Stacks):**
   - Provide a publicly accessible HTTPS endpoint (e.g., via ngrok, Cloudflare Tunnel, or webhook testing service):
     ```bash
     SMOKE_WEBHOOK_URL="https://your-domain.ngrok-free.app/webhook" bash scripts/smoke-prod.sh
     ```
   - The smoke test suite registers this URL, publishes events, and validates delivery.
2. **Option (b) - Internal Testing Flag (`WEBHOOK_ALLOW_PRIVATE_HOSTS` / `ALLOW_LOCAL_WEBHOOKS`):**
   - Permitted strictly in `development` and `test` environments (`APP_ENV=test` or `APP_ENV=development`).
   - In production (`APP_ENV=production`), `Config.Validate` actively aborts if `ALLOW_LOCAL_WEBHOOKS` or `WEBHOOK_ALLOW_PRIVATE_HOSTS` is set to `true`, preventing misconfiguration in live environments.

### 6.2 Receiver Verification Engine (`scripts/webhook-receiver`)
A reference receiver implementation is provided in `scripts/webhook-receiver/main.go`:
- Validates headers `X-Webhook-Id`, `X-Webhook-Timestamp`, and `X-Webhook-Signature` (`v1=<hex>`).
- Calls `pkg/webhook.VerifyV2(secret, ts, id, body, sig, time.Now(), 5*time.Minute)`:
  - Constant-time HMAC comparison prevents timing side-channels.
  - Replay protection rejects requests older or newer than the 5-minute tolerance window.
- Test mode verification (enforced identically by Step `[7/8]` of both `scripts/smoke-prod.sh` and `scripts/smoke-prod.ps1` — any non-zero exit fails the smoke suite):
  ```bash
  go run ./scripts/webhook-receiver --test
  ```
  Runs a comprehensive automated test asserting valid delivery verification, replay attack rejection with `ErrTimestampExpired`, and payload tamper detection with `ErrSignatureMismatch`.
