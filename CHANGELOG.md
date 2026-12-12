# Changelog

All notable changes to the **Task Manager REST API** project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

---

## [Unreleased]

---

## [1.2.5] - 2026-12-12

> **Release Note:** Patch release adding free CI security/quality guardrails (CodeQL, OWASP ZAP DAST baseline, Cosign SBOM attestation, per-package coverage gates, tag-triggered GitHub Releases, active `main` branch protection), a 3-run `pprof` + `k6` profiling case study, unified stdlib `cmd/tool` CLI, and post-`v1.2.4` reliability fixes. See [`docs/RELEASE_NOTES_v1.2.5.md`](docs/RELEASE_NOTES_v1.2.5.md).

### Added
- **CodeQL Go Static Analysis (G3)**: Added `.github/workflows/codeql.yml` (push/PR to `main` + weekly schedule, pinned `github/codeql-action/*@v4.39.6`) uploading Go SARIF results to GitHub Code Scanning and documented alert triage in [`docs/security.md`](docs/security.md).
- **OWASP ZAP DAST Baseline (G4)**: Added `.github/workflows/dast-baseline.yml` spinning up an ephemeral stack (`docker compose up -d --wait api`) for passive OpenAPI scanning (`zap-api-scan.py -S`), failing on `High` alerts, storing HTML/JSON artifacts, and tracking exceptions in `.zap/rules.tsv`.
- **Cosign SPDX SBOM Attestation (G5)**: Added keyless `cosign attest --type spdxjson` step to `.github/workflows/ci.yml` and digest-pinned `cosign verify` / `cosign verify-attestation` guides in [`README.md`](README.md) and [`SECURITY.md`](SECURITY.md).
- **Critical Package & File Coverage Gates (G6)**: Added `scripts/check-coverage.sh` wired into CI to publish `coverage-by-package.txt` and enforce minimum coverage (`internal/service` ≥ 65%, `internal/authz` ≥ 80%, `internal/service/auth_service.go` ≥ 70%, `internal/worker/outbox_relay.go` ≥ 70%).
- **Automated Tag Releases & Main Branch Protection (G7, G8)**: Added `.github/workflows/release.yml` (extracts matching `CHANGELOG.md` notes, runs `go test -race -short ./...`, builds Linux binaries + SPDX SBOM + `SHA256SUMS`, publishes GitHub Release on `v*` tags) and documented active `protect-main` ruleset in [`docs/repo-settings.md`](docs/repo-settings.md).
- **Profiling Case Study (`pprof` + `k6`, G9)**: Recorded 3-run local profiling baseline in [`docs/performance.md`](docs/performance.md) (median `p95 = 17.47 ms`, `97.27 req/s`, CPU 13.9%–15.8%, confirming `bcrypt` cost 12 on login and socket I/O in steady state).
- **New Endpoint Security & Docs Checklist (G2)**: Added standardized 7-item endpoint checklist to [`CONTRIBUTING.md`](CONTRIBUTING.md) and `.github/pull_request_template.md`.

### Changed
- **Mandatory Permission Route Helper (G1)**: Added `protected(group, method, path, perm, handlers...)` in `internal/transport/http/route_helpers.go` (panics on empty permission) and migrated project, task, comment, attachment, tag, webhook, and admin route groups in `internal/transport/http/router.go`.
- **Unified stdlib Admin/Maintenance CLI**: Consolidated `cmd/tools/create-admin` and `cmd/tools/encrypt-webhook-secrets` into `cmd/tool` using stdlib `flag.NewFlagSet` (zero new dependencies), shipping `/app/tool` in `Dockerfile` and updating `Makefile`, `.github/workflows/release.yml`, `scripts/smoke-prod.{sh,ps1}`, and webhook runbooks.
- **Dependency Update Workflow**: Removed `.github/dependabot.yml` weekly version-update PRs while keeping weekly `.github/workflows/security-scheduled.yml` (`govulncheck` + `Trivy`) and GitHub Dependabot Security Alerts.

### Fixed
- **MinIO Backup Staging Race & Strict `.sha256` Restore Checks (B1)**: Staged MinIO archives outside `BACKUP_DIR` with atomic moves and 24h stale staging cleanup in `scripts/backup-minio.sh`, required `.sha256` verification on restore in `scripts/restore-minio-drill.sh` (with `shasum -a 256` fallback) and `scripts/restore-from-offsite.sh`, and passed `BACKUP_REQUIRE_ENCRYPTION="true"` consistently in `deploy/backup/run-backup.sh`.
- **Retention Config Validation, Keyset Batching & Commit-Safe Metrics (B2a)**: Rejected `<= 0` for all 4 `RETENTION_*` env vars in `Config.Validate`, updated `ListAttachmentKeysForExpiredTasks` to keyset-batched pagination (`ta.id > @cursor_id LIMIT @batch_limit`), and recorded `RetentionPurgedRowsTotal` after `WithTx` commit for transactional purges (and before error return for non-transactional partial batches).
- **Idempotency Race Test & `UPDATE` Soft-Delete SQL Lint (B2b)**: Added unit test covering `pgx.ErrNoRows` → `409 IDEMPOTENCY_IN_PROGRESS` in `idempotency_test.go`, extended `TestQueriesSoftDeleteLint` to check `UPDATE` statements, and added missing `deleted_at IS NULL` filters to `UnassignTasksByProjectAndUser`, `RecordFailedLogin`, and `ResetFailedLogin`.
- **Runbook & Security Docs Cleanup (B3)**: Removed duplicated `backup_s3_ro` block and specified admin MinIO credentials for DR restore in [`docs/runbooks/backup-restore.md`](docs/runbooks/backup-restore.md), synced latest drill summaries in [`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md), and updated the `cosign` example in [`docs/security.md`](docs/security.md).
- **CodeQL Alert #1 & Trivy CVE Remediation**: Bounded `int64 -> int` conversion in `internal/cache/redis.go` (`clampNonNegativeInt`) closing CodeQL `go/incorrect-integer-conversion`, and upgraded `github.com/klauspost/compress` to `v1.20.2` (`CVE-2026-116591`).

---

## [1.2.4] - 2026-12-10

> **Release Note:** Patch release hardening MinIO off-site backup encryption, transactional retention durability, static SQL/route guardrails, and documentation accuracy with zero added containers and zero infrastructure cost. See [`docs/RELEASE_NOTES_v1.2.4.md`](docs/RELEASE_NOTES_v1.2.4.md).

### Added
- **Encrypted MinIO Off-Site Backups & Safe Remote Pruning ([ADR-0027](docs/adr/0027-minio-offsite-backup-format.md))**: `scripts/backup-minio.sh` packs and client-side encrypts MinIO snapshots into `*.tar.gz.age` + `.sha256`; `deploy/offsite-sync/sync.sh` refuses unencrypted MinIO artifacts; `deploy/offsite-sync/prune-remote.sh` prunes by snapshot filename UTC timestamp; `scripts/restore-minio-drill.sh` verifies, decrypts, and restores `.tar.gz.age` archives; added `scripts/test-backup-sync-dry-run.sh`.
- **Durable Transactional Retention & Batched Purges**: Added migration `000015_pending_object_deletions`, transactional key persistence inside `ProcessCleanupRetentionData`, scheduled `@every 5m` `storage:process_pending_deletions` worker with exponential backoff and max-retry exhaustion metrics (`pending_object_deletions_exhausted`, `pending_object_deletions_errors_total`), `PendingObjectDeletionsStuck` alert rule, batched retention `DELETE`s (`RETENTION_BATCH_SIZE=1000`), env-driven retention windows (`RETENTION_*_DAYS`), and `retention_purged_rows_total{table}`.
- **Static & Fail-Closed Guardrails**: Added `TestQueriesSoftDeleteLint` (`internal/repository/queries_lint_test.go`), `TestRouter_AllRoutesFailClosed` (`internal/transport/http/router_routes_test.go`), `compose-config-check` CI job, and `.gitattributes` (`*.sh text eol=lf`).
- **Privacy & Erasure Documentation ([ADR-0028](docs/adr/0028-erasure-and-backup-retention.md))**: Documented deleted-data lifecycle inside immutable encrypted backups, post-restore erasure procedure, and `ExportUserComments` soft-delete filtering policy.

### Fixed
- **Soft-Delete Query Gaps**: Added `u.deleted_at IS NULL` and active project check to `ListTasksDueSoon`; aligned `ExportUserComments` to exclude comments on soft-deleted tasks/projects.
- **Auth Startup Hardening**: Removed hardcoded bcrypt dummy hash fallback in `NewAuthService`, returning `(AuthService, error)` fail-fast on startup.
- **Least-Privilege Backup & Isolation**: Switched `backup` to read-only MinIO credentials (`BACKUP_S3_ACCESS_KEY=backup_s3_ro` / `BACKUP_S3_SECRET_KEY`), isolated `backup_metrics_prod` vs `offsite_metrics_prod` (served on `backup:9105/metrics` and `backup:9106/metrics`), and added `bind.create_host_path: false` + fail-fast `rclone.conf` check in `deploy/offsite-sync/entrypoint.sh`.
- **Idempotency Race Condition**: Returned `409 Conflict` (`IDEMPOTENCY_IN_PROGRESS`) when `GetIdempotencyKey` hits `pgx.ErrNoRows` during concurrent stale-lock deletion.
- **Documentation & Smoke Script Accuracy**: Aligned `docs/security.md` and `docs/erd.md` with actual `bcrypt` (cost 12) + JWT `HS256`, added `Out of Scope by Design` and k6 host hardware specs, and enforced `/app/create-admin` lockout unlock without `ADMIN_TOKEN` fallback warnings in `scripts/smoke-prod.{sh,ps1}`.

---

## [1.2.3] - 2026-12-08

> **Release Note:** Completes single-node production hardening with client-side encrypted off-site backups, host/container monitoring, ADR-0026 account deletion safety, ADR-0025 retention enforcement, Cosign/SBOM supply-chain signing, and portfolio-ready architecture documentation. See [`docs/RELEASE_NOTES_v1.2.3.md`](docs/RELEASE_NOTES_v1.2.3.md) and [`docs/production-readiness.md`](docs/production-readiness.md).

### Added
- **Client-Side Encrypted Off-Site Backups ([ADR-0024](docs/adr/0024-backup-and-recovery-policy.md))**: Added read-only PostgreSQL role `backup_ro` (`000014`), `age v1.4.0` encryption (`.dump.age`), least-privilege `offsite-sync` container (`offsite_egress`, `/backups:ro`, `rclone copy`), `scripts/restore-from-offsite.sh`, `scripts/restore-minio-drill.sh`, `scripts/seed-tasks.sh`, and 100k-task off-site restore drill evidence in [`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md).
- **Host & Container Monitoring**: Added `node-exporter` and `cadvisor` to `docker-compose.monitoring.yml`, 9 host/container alert rules (`deploy/prometheus/alerts.yml`), `Host & Containers Overview` Grafana dashboard, and live 2-severity Alertmanager verification in [`docs/runbooks/alerts.md`](docs/runbooks/alerts.md).
- **Supply-Chain & Scheduled Security**: Added keyless Cosign signing, Syft SPDX SBOM, and SLSA build provenance to `.github/workflows/ci.yml`, weekly `.github/workflows/security-scheduled.yml`, and strict Markdown link checking (`scripts/check-markdown-links.py`).
- **Chaos & Reliability Testing**: Added `scripts/chaos-test.sh` and [`docs/reliability-tests.md`](docs/reliability-tests.md) (`3/3 PASSED`).
- **Architecture, Demo & Community Health**: Added [`docs/architecture.md`](docs/architecture.md), [`docs/engineering-notes.md`](docs/engineering-notes.md), [`docs/configuration.md`](docs/configuration.md), [`docs/development.md`](docs/development.md), `make demo` (`scripts/demo.sh`), [`LICENSE`](LICENSE), [`SECURITY.md`](SECURITY.md), [`CONTRIBUTING.md`](CONTRIBUTING.md), GitHub templates, and README screenshots (`docs/images/`).

### Fixed
- **Owned Projects on Account Deletion ([ADR-0026](docs/adr/0026-owned-projects-on-account-deletion.md))**: `DELETE /api/v1/me` blocks (`409 Conflict`) when owning shared projects and auto-soft-deletes solo owned projects.
- **ADR-0025 Data Retention Job**: Added `task:cleanup_retention_data` (`webhook_deliveries` 30d, `audit_logs` 90d, soft-deleted `tasks`/`projects` 30d + MinIO attachment cleanup).
- **Storage Cleanup Observability**: Replaced ignored `_ =` enqueue errors with structured logging, `storage_delete_enqueue_failures_total`, and `StorageDeleteEnqueueFailed` alert.
- **Alertmanager Routing**: Added `slack_critical_webhook_url` fallback and removed `inhibit_rules` to prevent empty-`instance` cross-inhibition.

---

## [1.2.2] - 2026-12-04

> **Release Note:** Hardens **single-node** production deployments (`docker-compose.prod.yml` + `docker-compose.monitoring.yml`). See [`docs/production-readiness.md`](docs/production-readiness.md) for verification evidence and known non-HA limitations.

### Added
- **Redis Queue Durability & Cache Separation**: Dedicated `redis-queue` (`noeviction` + AOF) and `redis-cache` (`allkeys-lru`, AOF disabled) with `Config.Validate` preventing shared Redis in production unless `ALLOW_SHARED_REDIS=true`.
- **Backups without Docker socket access (least privilege) & Restore Drills ([ADR-0024](docs/adr/0024-backup-and-recovery-policy.md))**: Added `deploy/backup/` container (PostgreSQL `pg_dump` + `.sha256` + MinIO snapshots, no Docker socket), `scripts/restore-drill.sh`, [`docs/runbooks/backup-restore.md`](docs/runbooks/backup-restore.md), and [`docs/runbooks/restore-drill-log.md`](docs/runbooks/restore-drill-log.md).
- **Production Monitoring & Alerting**: Added `docker-compose.monitoring.yml` (Prometheus, Alertmanager, Grafana, Postgres/Redis exporters), 11 alert rules (`deploy/prometheus/alerts.yml`), and [`docs/runbooks/alerts.md`](docs/runbooks/alerts.md).
- **Account Self-Service & Data Retention ([ADR-0025](docs/adr/0025-data-retention-and-account-deletion.md))**: Added `DELETE /api/v1/me` (password confirmation + token/cache revocation) and rate-limited `GET /api/v1/me/export` with Swagger docs and `TestAccountDeletion_And_Export` integration tests.
- **15-Step Extended Smoke Suite**: Added Redis policy/AOF (`[12/15]`), read-only API rootfs (`[13/15]`), PostgreSQL restore drill (`[14/15]`), and Prometheus target UP + `APIDown` alert pending (`[15/15]`) checks to `scripts/smoke-prod.sh` and `scripts/smoke-prod.ps1`, plus automated `/app/create-admin` bootstrap in `[8/15]`.
- **Production Readiness Checklist**: Added [`docs/production-readiness.md`](docs/production-readiness.md) and [`docs/RELEASE_NOTES_v1.2.2.md`](docs/RELEASE_NOTES_v1.2.2.md).

### Changed
- **Container & Network Hardening (`docker-compose.prod.yml`)**: Added `mem_limit`/`cpus`, `x-logging` rotation, `cap_drop: [ALL]`, `no-new-privileges:true`, `read_only: true` on `api`, `frontend`/`backend` (`internal: true`) network segmentation, and required `${IMAGE_TAG:?}` (removing `1.0.0` fallback).
- **Outbox Cleanup Cadence**: Configured outbox cleanup scheduler cadence to `@every 6h` (preserving the 7-day processed `outbox_events` retention window per [ADR-0025](docs/adr/0025-data-retention-and-account-deletion.md)) and documented `at-least-once` delivery + `X-Webhook-Id` idempotency in [`docs/webhooks.md`](docs/webhooks.md).
- **Immediate Admin Demotion**: Role updates revoke refresh tokens and invalidate auth/user caches immediately.

---

## [1.2.1] - 2026-11-29

> **Release Note:** Git tag `v1.2.0` exists as a historical pre-release/deprecated tag and is **superseded by `v1.2.1`** due to known defects uncovered during hardening: (1) outbox duplicate deliveries across concurrent API replicas, (2) account lockout counter reset/window bug and `423 Locked` user enumeration, (3) webhook secret decryption fallback signing with raw `enc:v1:` ciphertext, and (4) non-transactional outbox fallback branches in domain services. Do not deploy `v1.2.0`; use `v1.2.1` or later.

### Fixed
- **Outbox Multi-Replica Deduplication (`000012_outbox_claim_lease`, Task P1–P5)**:
  - Replaced non-atomic `FetchPendingOutboxEvents` + separate status update with atomic `ClaimOutboxEvents` (`status = 'processing'`, `locked_at = NOW()`, `FOR UPDATE SKIP LOCKED`), eliminating duplicate deliveries across concurrent API replicas.
  - Added automatic stale-lease reclamation (`ReclaimStaleOutboxEvents`) after `OUTBOX_LEASE_SECONDS` and verified with two-replica integration and smoke tests.
- **Account Lockout Counter & Anti-Enumeration ([ADR-0022](docs/adr/0022-login-response-and-lockout-abuse.md), Task Q1–Q3b)**:
  - Fixed `RecordFailedLogin` SQL to reset the counter when `last_failed_login_at` falls outside `AUTH_LOCKOUT_WINDOW` or after an expired lockout, using configurable `AUTH_LOCKOUT_THRESHOLD`, `AUTH_LOCKOUT_DURATION`, and `AUTH_LOCKOUT_WINDOW`.
  - Replaced distinct `423 Locked` login responses with uniform `401 Unauthorized` across nonexistent emails, wrong passwords, and locked accounts, paired with structured security logs and `dummyHash` timing equalization.
- **Webhook Secret Decryption & Ciphertext Signing Guard (Task R1)**:
  - Removed silent fallback that could sign webhooks with raw `enc:v1:` ciphertext on decryption failure; delivery now fails explicitly if decryption fails, and legacy plaintext secrets are blocked unless `WEBHOOK_ALLOW_LEGACY_PLAINTEXT=true`.
- **Transactional Consistency & Dead Code Removal (Task T1–T3)**:
  - Removed unused `DispatchEvent` / `EventDispatcher` dead code and eliminated all non-transactional fallback `else` branches in `TaskService`, `CommentService`, `AttachmentService`, and `ProjectService`.

### Added
- **Webhook Encryption Key Ring & Key Rotation (Task R2–R4)**:
  - Added `pkg/crypto.KeyRing` supporting multiple named keys (`WEBHOOK_ENCRYPTION_KEYS`, `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID`) with `enc:v1:<keyID>:<nonce>:<ciphertext>` format and webhook ID as AES-GCM AAD.
  - Added `cmd/tools/encrypt-webhook-secrets` CLI (`--dry-run`, `--batch-size`, `--rotate-to <keyID>`) and zero-downtime key rotation runbook ([`docs/runbooks/webhook-key-rotation.md`](docs/runbooks/webhook-key-rotation.md)).
- **Minimal RBAC Administration & Audit Logs (`000013_audit_logs`, [ADR-0023](docs/adr/0023-admin-auditor-scope.md), Task S1–S5)**:
  - Added `cmd/tools/create-admin --email <email>` CLI for out-of-band admin bootstrapping (without password CLI flags).
  - Added `PATCH /api/v1/admin/users/:id/role` (last-admin protection + refresh token revocation), `POST /api/v1/admin/users/:id/unlock`, and keyset-paginated `GET /api/v1/admin/audit/events` (`admin` and `auditor` read-only).
  - Wired all `domain.RolePermissions` capabilities to real HTTP routes and removed unused `users:read`.
- **Extended Production Smoke & Race-Checked Integration CI (Task T4, U1–U2)**:
  - Unified Bash (`scripts/smoke-prod.sh`) and PowerShell (`scripts/smoke-prod.ps1`) smoke suites across 11 checks (including uniform 401 lockout, `enc:v1:` DB verification, and `--scale api=2` outbox deduplication).
  - Enabled `-race` on CI integration tests (`go test -v -tags=integration -race -timeout 240s ./...`).

### Security
- Enforced `WEBHOOK_ENCRYPTION_KEY` or `WEBHOOK_ENCRYPTION_KEYS` requirement in non-test environments (`Config.Validate`).
- Enforced strict Separation of Duties in ADR-0023: `admin` has no cross-user task/project bypass, and `auditor` is strictly read-only on audit logs, system metrics, and webhook delivery inspection.

---

## [1.2.0] - 2026-11-27 *(Deprecated — superseded by `1.2.1`; do not deploy)*

> **Deprecation Warning:** Tag `v1.2.0` has known bugs (outbox multi-replica duplicate delivery, lockout window/enumeration issue, webhook `enc:v1:` fallback signing, and non-transactional service fallbacks). Upgrade to `v1.2.1` or newer.

### Security
- **AES-256-GCM Webhook Secret Encryption ([ADR-0020](docs/adr/0020-transactional-outbox-pattern.md))**:
  - Implemented standalone cryptographic package `pkg/crypto` providing authenticated symmetric encryption (`AES-256-GCM`) with random 12-byte nonces generated via `crypto/rand`.
  - All webhook signing secrets are encrypted prior to database insertion; ciphertext is stored as Base64 in PostgreSQL (`webhooks.secret`).
  - Implemented zero-downtime rolling update decryption fallback: seamlessly decrypts encrypted ciphertext while transparently supporting legacy plaintext secrets.
- **Decoupled Webhook Secrets from Queue Payloads ([ADR-0020](docs/adr/0020-transactional-outbox-pattern.md))**:
  - Completely removed signing secrets from Asynq/Redis task payloads (`SendWebhookPayload`).
  - Background workers now load and decrypt the webhook secret directly from the database at execution time, eliminating risk of secret exfiltration via Redis persistence dumps or loggers.
- **Account Lockout Policy ([ADR-0021](docs/adr/0021-account-lockout-and-advanced-rbac.md))**:
  - Mitigated distributed credential stuffing and botnet brute-force attacks by enforcing a stateful account lockout: 5 consecutive failed login attempts automatically lock the user account for 15 minutes (`locked_until = NOW() + INTERVAL '15 minutes'`).
  - Standard RFC 9457 error response: returns HTTP `423 Locked` (`ACCOUNT_LOCKED`).
  - Automated Self-Healing: Accounts automatically recover after 15 minutes without requiring administrator manual intervention. Successful logins reset the failure counter to 0.
- **Timing Attack & User Enumeration Resistance**:
  - The login pipeline executes dummy bcrypt password hash comparisons for both nonexistent email addresses and currently locked accounts, guaranteeing uniform latency and eliminating timing discrepancies.
- **Advanced Role-Based Access Control (RBAC) & Separation of Duties ([ADR-0021](docs/adr/0021-account-lockout-and-advanced-rbac.md))**:
  - Introduced the `auditor` system role (`domain.RoleAuditor`) alongside `admin` and `user`.
  - Implemented capability-based middlewares `RequireAnyRole` and `RequirePermission`.
  - Auditor role is granted read-only visibility into system health, audit logs, Prometheus metrics (`GET /api/v1/system/metrics`), and webhook deliveries, while being strictly barred (HTTP 403) from modifying configurations or inspecting personal user task contents.

### Added
- **Transactional Outbox Pattern for Webhooks ([ADR-0020](docs/adr/0020-transactional-outbox-pattern.md))**:
  - Introduced relational `outbox_events` table (migration `000010_create_outbox_events`) to record domain events inside the identical ACID transaction as the business operation, completely eliminating the dual-write problem and phantom events.
  - Built robust background polling relay worker `internal/worker/outbox_relay.go` utilizing PostgreSQL concurrency-safe `SELECT ... FOR UPDATE SKIP LOCKED` batch queries.
  - Added dead-letter failure handling: automatically increments event retry counts and transitions persistent errors to `status = 'failed'` after 5 attempts.
  - Added periodic retention cleanup cron task (`task:cleanup_old_outbox_events` running `@every 6h`) that prunes processed outbox events older than 7 days.
- **Database Migrations**:
  - `000010_create_outbox_events`: Schema migration and partial index for transactional outbox pattern.
  - `000011_add_account_lockout_to_users`: Added `failed_login_attempts`, `locked_until`, `last_failed_login_at` to `users` and expanded role constraint to include `auditor`.
- **Architecture Decision Records**:
  - **[ADR-0020](docs/adr/0020-transactional-outbox-pattern.md)**: Transactional Outbox Pattern for Reliable Webhook Event Dispatching.
  - **[ADR-0021](docs/adr/0021-account-lockout-and-advanced-rbac.md)**: Account Lockout Policy and Advanced Role-Based Access Control (RBAC).

### Changed
- Refactored core domain services (`TaskService`, `CommentService`, `AttachmentService`, `ProjectService`) to persist domain events into `outbox_events` within `store.WithTx`, removing immediate synchronous Asynq enqueue calls from HTTP request lifecycles.
- Re-architected background worker startup in `cmd/api/main.go` to orchestrate Asynq processor, scheduler, and OutboxRelay simultaneously with graceful shutdown synchronization.

---

## [1.1.1] - 2026-11-27

### Fixed
- **Docker Compose Production Image Tag**: Enforced `${IMAGE_TAG:?}` in `docker-compose.prod.yml` to prevent accidental rollbacks or running unversioned stale images.
- **MinIO Gateway Reverse Proxy Route**: Hardened Caddy reverse proxy routing for object storage (`/task-attachments/*`), explicitly restricting public HTTP requests to `GET` only (blocking unauthorized `PUT`, `DELETE`, `POST`) while ensuring seamless streaming and download.
- **Project Member Role Demotion & Removal Transaction**: Wrapped project member role updates (`UpdateMemberRole`) and member removals (`RemoveMember`) in atomic database transactions (`store.ExecTx`), ensuring project member deletion, role modification, and task unassignment occur atomically before cache invalidation.
- **Atomic Attachment Quota Reservation**: Eliminated TOCTOU race conditions under parallel file uploads by implementing PostgreSQL transaction-level advisory locks (`pg_advisory_xact_lock`) with deterministic ordering (`user_id -> task_id`). Added resilient orphan cleanup fallback if subsequent database recording fails.

### Changed
- **Webhook Management & Access Policy ([ADR-0019](docs/adr/0019-webhook-management-policy.md))**:
  - Enforced project webhook authorization matrix in `authorizeWebhookAccess`: project-scoped webhooks are strictly manageable by project owners only (editors and viewers are denied access).
  - Anti-IDOR enforcement: unauthorized or cross-project webhook lookup and mutation attempts consistently return RFC 9457 `404 Not Found` (never 403).
  - Inactive webhooks of removed or demoted members remain disabled and can only be managed, viewed, or deleted by project owners.
- **Deprecated Webhook Signature Cleanup**:
  - Removed obsolete legacy signature helper functions `ComputeSignature` and `VerifySignature` from `pkg/webhook`, consolidating exclusively on the Webhook V2 signing standard (`SignV2` and `VerifyV2`).

### Security
- **Go Toolchain Pinning & Scanner Hardening**:
  - Pinned Go toolchain to `go1.27.4` in `go.mod` (`toolchain go1.27.4`) and Dockerfile builder stage (`golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280`).
  - Resolved standard library advisories `GO-2026-6859` (HTTP/1 server crash in `net/http`) and `GO-2026-6809` (intermediate CA distrust in `crypto/x509`), achieving **0 vulnerabilities** in `govulncheck ./...`.
  - Pinned security scanner versions across CI and reproduction documentation: `gosec@v2.30.0`, `gitleaks:v8.24.0`, `trivy:0.76.2`.
  - Added CI Go version verification (`go-version-file: 'go.mod'` + `Verify Go Version`) across all workflows.

---

## [1.1.0] - 2026-11-18

### Breaking Changes
- **User Privacy Hardening (Task Comments & Webhooks)**:
  - Removed `email` field from `CommentResponse` DTO (`GET /api/v1/tasks/{id}/comments`, `POST /api/v1/tasks/{id}/comments`, `PATCH /api/v1/tasks/{id}/comments/{commentId}`).
  - Removed `email` field from `comment.created` webhook event data payload. Only non-sensitive public attributes (`author` display name, `user_id` UUID) are exposed to project collaborators and webhook subscribers.
- **Webhook V2 Signature & Anti-Replay Architecture**:
  - Deprecated legacy `X-Webhook-Signature: sha256=<hex>` header.
  - Upgraded all deliveries to **Webhook V2** standard:
    - Added `X-Webhook-Id: <delivery_uuid>` (stable across all retries of the event).
    - Added `X-Webhook-Timestamp: <unix_seconds>` (fresh timestamp generated per attempt).
    - Added `X-Webhook-Signature: v1=<hmac_hex>` computed over `<timestamp>.<delivery_id>.<raw_body_bytes>`.
    - Added `id` field to the top-level webhook event envelope JSON.
  - **Strict Secret Policy**: User-supplied webhook secrets must now be at least 32 characters (auto-generates 24-byte crypto random string if omitted).
  - **Write-Only Secret Visibility**: Webhook secrets are returned only once upon creation (`POST /api/v1/webhooks`) and masked (`""` / omitted) in `GET`, `LIST`, and `PATCH` endpoints.

### Added
- **Centralized Authorization & Task Access Policy (ADR-0018)**:
  - Introduced pure functional authorization package `internal/authz` implementing the comprehensive permission matrix defined in [ADR-0018](docs/adr/0018-task-access-policy.md).
  - Integrated `authz.Can` across all service layers: `TaskService`, `CommentService`, and `AttachmentService`.
  - Added project collaborator cleanup: removing a member automatically resets assigned tasks (`assignee_id = NULL`) and deactivates their project webhooks.
  - Anti-IDOR enforcement: unauthorized access attempts return RFC 9457 `404 Not Found` (never 403) to prevent resource existence enumeration.
  - Comprehensive live database integration test matrix in `internal/service/authz_matrix_integration_test.go` using Testcontainers.
- **Webhook V2 Verification Library**:
  - Introduced `pkg/webhook.SignV2` and `pkg/webhook.VerifyV2` with constant-time comparison and 5-minute configurable timestamp tolerance window.
  - Added sentinel errors: `ErrSignatureMismatch`, `ErrTimestampExpired`, `ErrInvalidSignatureFormat`, `ErrInvalidTimestampFormat`.
  - Integration guide with Go, Node.js, and Python verification code in [`docs/webhooks.md`](docs/webhooks.md).
- **Webhook Delivery Lifecycle Hardening**:
  - Configurable `WEBHOOK_MAX_RETRY` (env, default: 6) with 15s task execution timeout.
  - Sentinel error `webhook.ErrBlockedIP` for anti-SSRF dialer rejections, replacing string-based matching in worker processor.
  - Automatic deactivation of project webhooks (`DeactivateProjectWebhooksByUser`) when project collaborators are removed or demoted to `viewer`.
  - Restricted `ListActiveWebhooksForEvent` to ensure project webhooks strictly dispatch events to active project owners/editors.
- **Attachment Quotas & Secure Download**:
  - Enforced storage limits via `MAX_ATTACHMENTS_PER_TASK` (default 20) and `MAX_USER_STORAGE_MB` (default 500MB).
  - Safe attachment download streaming using `mime.FormatMediaType` and `X-Content-Type-Options: nosniff`.
  - Resilient orphan cleanup: failed `storage.Delete` calls enqueue background retry tasks (`storage:delete_object`).
- **Production Hardening & CI/CD Enhancements**:
  - Strict configuration startup validation for `APP_ENV`, `GIN_MODE=release`, `REDIS_PASSWORD`, and `RequestTimeout < InProgressLockTTL`.
  - Race-safe idempotency handling: conditional stale lock deletion using `locked_at` and HTTP 409 `IDEMPOTENCY_IN_PROGRESS` on race collisions.
  - Base container images pinned by immutable SHA-256 digests across all Compose configurations.
  - Full Git history secret scanning via Gitleaks action.
  - Code coverage threshold enforcement ($\ge 65\%$ on service layer) and artifact report uploads.
  - Production smoke test automation scripts for POSIX Bash (`scripts/smoke-prod.sh`) and Windows PowerShell (`scripts/smoke-prod.ps1`).

---

## [1.0.0] - 2026-11-16

### Added
- **Core Task Management**:
  - Complete CRUD for tasks with priority, status lifecycle, deadlines, and project assignment.
  - High-performance keyset (cursor-based) pagination and English/Vietnamese full-text search powered by PostgreSQL GIN and `websearch_to_tsquery`.
- **Project Collaboration & RBAC**:
  - Project workspace sharing with fine-grained role-based permissions (`owner`, `editor`, `viewer`).
  - Strict membership validation ensuring task assignees belong to the respective project.
- **Task Comments & Audit Trail**:
  - Nested task comments with moderation and update/delete authorization controls.
- **File Attachments (MinIO / S3)**:
  - File attachment upload and download integrated with AWS S3-compatible MinIO object storage.
  - Strict MIME type allowlist enforcement and content sniffing via `http.DetectContentType` to prevent polyglot file execution.
- **Asynchronous Background Processing (Redis & Asynq)**:
  - Asynchronous task deadline email reminder scanner.
  - Webhook dispatcher with HMAC-SHA256 signature verification (`X-Webhook-Signature`).
  - Automated recurring cleanup jobs for expired refresh tokens and 24-hour completed idempotency records.
- **Observability & Operational Metrics**:
  - Prometheus `/metrics` endpoint with HTTP request duration and error rate counters.
  - OpenTelemetry (OTel) distributed tracing integrated with Jaeger.
  - Declarative Prometheus alerting rules paired with Alertmanager notifications.
- **API Documentation & Quality Assurance**:
  - Auto-generated Swagger UI / OpenAPI 3.0 documentation with HTTP Basic Auth protection in production environments.
  - Automated API contract and property fuzz testing suite using Schemathesis.

### Security & Hardening
- **Timing Attack Mitigation**: Dynamic dummy bcrypt hash computed from the configured hasher (cost 12 in production) to ensure constant-time response for non-existent users during login.
- **JWT Parser Hardening**:
  - Enforced `jwt.WithExpirationRequired()` to reject tokens without an `exp` claim.
  - Added configurable `JWT_ISSUER` and `JWT_AUDIENCE` options.
  - Masked internal parser errors to avoid information leakage in `AuthMiddleware`.
- **Strict Trusted Proxies**: Restricted reverse proxy trust to the static Caddy container IP (`172.28.0.2,127.0.0.1`), preventing client IP spoofing via manipulated `X-Forwarded-For` headers.
- **Fail-Fast Production Validation**:
  - Strict validation at startup: halts immediately if default/insecure JWT secrets or `minioadmin` S3 credentials are detected in production.
  - Rejects CORS configurations with wildcard `*` or `localhost`/`127.0.0.1` origins in production.
  - Enforces `ServerWriteTimeout >= RequestTimeout` alignment.
- **SSRF Protection**: Hardened webhook HTTP transport blocking loopback, link-local, RFC 1918 private subnets, and Carrier-Grade NAT (CGNAT) ranges via custom socket dialer with redirects disabled.
- **Redis Authentication**: Added `--requirepass` enforcement and authenticated `redis-cli ping` healthcheck in production container compose.

### Fixed & Enhanced
- **Idempotency Dual TTL & Rollback**:
  - Separated short in-progress lock TTL (60s) from long terminal response TTL (24h).
  - Added automatic takeover of abandoned/stale reservation locks caused by crashes or timeouts.
  - Implemented immediate rollback (`DEL key`) if the request handler fails or response persistence encounters a database error, allowing immediate client retry without 409 Conflict.
- **Database Index Optimization**: Tuned composite indexes (Migration `000008`) for keyset pagination and full-text search, achieving sub-5ms query times under 100k task load.
- **HTTP Server Timeout Alignment**: Aligned request timeout (`30s`) with write timeout (`60s`), guaranteeing standard RFC 9457 `504 Gateway Timeout` problem responses.
- **Container Infrastructure**:
  - Pinned MinIO to `minio/minio:RELEASE.2024-11-07T00-52-28Z` and Caddy to `caddy:2.8-alpine`.
  - Configured static container IP `172.28.0.2` in `docker-compose.prod.yml`.
  - Synchronized dual semver tag patterns (`v{{version}}` and `{{version}}`) in GitHub Actions build workflows with `${IMAGE_TAG:-1.0.0}` fallback.
