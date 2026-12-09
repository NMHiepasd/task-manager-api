# Engineering Notes & Trade-Offs

This note summarizes the key architectural trade-offs behind **Task Manager REST API** and concrete bugs uncovered during local hardening and smoke testing. Every design targets **high reliability on a single node** without premature distributed complexity.

---

## 1. Ten Key Decisions & Trade-Offs

| # | Decision | Why This Choice | Alternative Considered | Trade-Off / Known Limit |
| :--- | :--- | :--- | :--- | :--- |
| **1** | **`sqlc` + `pgx/v5`** ([ADR-0001](adr/0001-why-gin-sqlc-pgx.md)) | Compile-time type safety with explicit SQL control (`FOR UPDATE SKIP LOCKED`, `tsvector`, advisory locks). | GORM / Ent | Hand-written SQL & updating `Querier` mock stubs on new queries. |
| **2** | **Keyset Cursor Pagination** ([ADR-0004](adr/0004-keyset-pagination-and-search.md)) | Constant-time `(created_at, id)` index seeks; avoids skipped/duplicated rows under concurrent writes. | `LIMIT / OFFSET` | Cannot jump directly to arbitrary page *N* without an opaque cursor. |
| **3** | **PostgreSQL `Idempotency-Key`** ([ADR-0007](adr/0007-idempotency-key-and-request-timeout.md)) | Atomic `INSERT` reservation with `params_hash` verification and stale-lock takeover survives cache restarts. | Redis-only idempotency | Adds one DB write per idempotent mutation; requires 24h cleanup job. |
| **4** | **Transactional Outbox** ([ADR-0020](adr/0020-transactional-outbox-pattern.md)) | Domain state and `outbox_events` commit in the same ACID `WithTx`, eliminating dual-write phantom events. | Direct Asynq enqueue in handlers | Adds `1s` polling relay latency; requires `at-least-once` consumer idempotency (`X-Webhook-Id`). |
| **5** | **Webhook V2 Signing + Anti-SSRF** ([ADR-0017](adr/0017-webhooks-system-asynq.md)) | `X-Webhook-Timestamp` + HMAC-SHA256 blocks replay (>5m); custom `net.Dialer` blocks loopback/private/metadata CIDRs. | Static HMAC without timestamp | Slightly more complex receiver verification; DNS rebinding checked at dial time. |
| **6** | **Anti-IDOR `404` Masking** ([ADR-0018](adr/0018-task-access-policy.md)) | Returns `404 Not Found` instead of `403 Forbidden` on unauthorized resources to prevent ID enumeration. | `403 Forbidden` | Harder for callers to distinguish "missing ID" from "no permission" during debugging. |
| **7** | **Uniform `401` Account Lockout** ([ADR-0022](adr/0022-login-response-and-lockout-abuse.md)) | Equalizes timing (`dummyHash`) and returns `401` across bad password, unknown email, and locked accounts. | Explicit `423 Locked` | Legitimate locked users cannot tell from the HTTP code alone that they hit lockout. |
| **8** | **AES-256-GCM Key Ring + `age` Backups** ([ADR-0024](adr/0024-backup-and-recovery-policy.md)) | Encrypts webhook secrets (`enc:v1:<keyID>:...`) and client-side `.dump.age` backups before leaving the host. | Plaintext secrets / host-only disk | Losing `WEBHOOK_ENCRYPTION_KEYS` or `BACKUP_AGE_IDENTITY_FILE` makes old data/backups unrecoverable. |
| **9** | **Split Redis Queue & Cache** ([ADR-0011](adr/0011-background-jobs-with-asynq-and-redis.md)) | Isolates Asynq (`noeviction` + AOF) from cache/rate-limiting (`allkeys-lru`), enforced by `Config.Validate()`. | Single shared Redis | Slightly higher baseline memory footprint (`384m` + `192m` caps). |
| **10** | **Single-Node Docker Compose** ([Production Readiness](production-readiness.md)) | Predictable ops, zero Kubernetes overhead, `p95 = 14.28ms` and `5s` DB restore RTO on 100k+ tasks. | Kubernetes + HA Postgres/Redis | No automatic failover across hosts; scaling requires migrating to managed HA datastores. |

---

## 2. Lessons Learned (Real Bugs Caught & Fixed)

1. **Multi-Replica Outbox Duplicate Deliveries (`v1.2.0` → `v1.2.1`)**
   - *What broke:* The initial outbox relay ran `FetchPendingOutboxEvents` (`SELECT`) followed by a separate status update. Under `--scale api=2`, both replicas claimed and dispatched the same events.
   - *Fix:* Replaced with atomic `ClaimOutboxEvents` (`UPDATE ... WHERE id IN (SELECT ... FOR UPDATE SKIP LOCKED)`) plus `locked_at` lease reclamation (`000012_outbox_claim_lease`), verified with a 2-replica smoke test.

2. **Silent Fallback Signing Webhooks with Ciphertext (`v1.2.0` → `v1.2.1`)**
   - *What broke:* When webhook secret decryption failed (e.g. missing key ring), a fallback branch passed the raw `enc:v1:` ciphertext as the HMAC key, silently breaking signature verification.
   - *Fix:* Removed the fallback so decryption failures abort delivery explicitly and log structured errors; legacy plaintext secrets remain blocked unless `WEBHOOK_ALLOW_LEGACY_PLAINTEXT=true`.

3. **Shared Redis Risking Asynq Job Eviction (`v1.2.1` → `v1.2.2`)**
   - *What broke:* Running cache-aside keys (`allkeys-lru`) and Asynq queues on the same Redis instance meant cache pressure could evict queued background jobs.
   - *Fix:* Split into `redis-queue` (`noeviction` + AOF) and `redis-cache` (`allkeys-lru`, no persistence), and enforced separation in `Config.Validate()` unless `ALLOW_SHARED_REDIS=true`.

4. **Off-Site Sync vs. `internal: true` Network Boundary (`v1.2.3`)**
   - *What broke:* Adding `rclone` off-site shipping directly inside the `backup` container would have required granting Internet egress to a container holding PostgreSQL and MinIO credentials.
   - *Fix:* Kept `backup` on `backend` (`internal: true`, read-only `backup_ro` role, client-side `age` encryption) and isolated `offsite-sync` on `offsite_egress` with `/backups:ro` and zero DB/MinIO credentials.
