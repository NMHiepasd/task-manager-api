# Release Notes: v1.2.1 — Production Hardening, Key Rotation & Minimal RBAC Administration

**Release Date:** November 29, 2026  
**Target Git Tag:** `v1.2.1`  
**Previous Public Release:** `v1.1.1` *(Note: Git tag `v1.2.0` exists as a deprecated tag and is **superseded by `v1.2.1`** due to known outbox duplicate-delivery, lockout counter/enumeration, and webhook secret decryption defects; do not deploy `v1.2.0`)*

---

## Executive Summary

Task Manager API **v1.2.1** resolves all pre-release reliability and security findings from `v1.2.0` and delivers complete production readiness:

1. **Zero-Duplicate Multi-Replica Outbox**: Atomic `ClaimOutboxEvents` leasing (`000012_outbox_claim_lease`) with automatic stale-lease reclamation ensures two concurrent API replicas never double-deliver webhook events.
2. **Anti-Enumeration Account Lockout ([ADR-0022](docs/adr/0022-login-response-and-lockout-abuse.md))**: Windowed failed-login counting with uniform `401 Unauthorized` responses prevents user enumeration while blocking distributed brute-force attacks.
3. **Key-Ring Webhook Encryption & Rotation**: Named AES-256-GCM key ring (`enc:v1:<keyID>:...`), strict failure on decryption errors (no ciphertext signing fallback), legacy migration CLI, and zero-downtime key rotation.
4. **Minimal Admin & Auditor RBAC ([ADR-0023](docs/adr/0023-admin-auditor-scope.md))**: CLI admin bootstrapping, atomic role management with last-admin protection, account unlock endpoint, and keyset-paginated `audit_logs` (`000013_audit_logs`).

---

## What's Changed

### Fixed
- **Outbox Duplicate Delivery**: Replaced `FetchPendingOutboxEvents` + post-fetch update with atomic `ClaimOutboxEvents` (`status = 'processing'`, `processing_started_at = NOW()`, `FOR UPDATE SKIP LOCKED`) and `ReclaimStaleOutboxEvents` after `OUTBOX_LEASE_SECONDS`.
- **Account Lockout Counter & Login Response**: Fixed `RecordFailedLogin` sliding-window reset logic, made threshold/duration/window configurable (`AUTH_LOCKOUT_*`), and standardized locked-account login responses to `401 Unauthorized` with dummy bcrypt hashing.
- **Webhook Secret Decryption**: Removed fallback that could sign payloads with `enc:v1:` ciphertext; legacy plaintext secrets require `WEBHOOK_ALLOW_LEGACY_PLAINTEXT=true` during migration only.
- **Service Transaction Consistency**: Removed all non-transactional `else` outbox/membership fallbacks across `TaskService`, `CommentService`, `AttachmentService`, and `ProjectService`, and deleted unused `DispatchEvent` dead code.

### Added
- **Webhook Key Ring & Tools**:
  - `WEBHOOK_ENCRYPTION_KEYS` (`id1:<key1>,id2:<key2>`) and `WEBHOOK_ENCRYPTION_ACTIVE_KEY_ID`.
  - `cmd/tools/encrypt-webhook-secrets` (`--dry-run`, `--batch-size`, `--rotate-to <keyID>`).
  - Key rotation runbook: [`docs/runbooks/webhook-key-rotation.md`](docs/runbooks/webhook-key-rotation.md).
- **Admin Endpoints & Audit Log (`000013_audit_logs`)**:
  - `cmd/tools/create-admin --email <email>` (no password CLI arguments).
  - `PATCH /api/v1/admin/users/:id/role` (`admin` only, last-admin `409 Conflict` guard, revokes all refresh tokens).
  - `POST /api/v1/admin/users/:id/unlock` (`admin` only, resets failed attempts and `locked_until`).
  - `GET /api/v1/admin/audit/events` (`admin` and `auditor`, keyset pagination).
- **Extended Smoke Suite & Race CI**:
  - 11-step parity across `scripts/smoke-prod.sh` and `scripts/smoke-prod.ps1`, including `--scale api=2` outbox deduplication, `enc:v1:` DB check, and uniform `401` lockout check.
  - Integration tests in CI run with `-race`.

### Security
- Mandatory webhook encryption key configuration (`WEBHOOK_ENCRYPTION_KEY` or `WEBHOOK_ENCRYPTION_KEYS`) in non-test environments.
- Strict Separation of Duties: `admin` has no cross-user task/project bypass; `auditor` is strictly read-only.

---

## Database Migrations

- **`000012_outbox_claim_lease`**: Adds `processing_started_at` and updates `outbox_events` status constraint/indexes for atomic claiming.
- **`000013_audit_logs`**: Creates `audit_logs` table with keyset pagination indexes.

---

## Verification Evidence

- **CI Pipeline**: Lint (`golangci-lint`), Security (`govulncheck`, `gosec`), Secret Scan (`gitleaks`), Unit Tests (`-race`), Migration Up/Down/Up (`000001`–`000013`), and Integration Tests (`-race`) all green on `main`.
- **Production Smoke Suite**: `11/11 PASSED` on commit `d0a3c78` (`2026-11-29 07:30:41Z`) with `--scale api=2` (see [`docs/smoke-test.md`](docs/smoke-test.md)).
