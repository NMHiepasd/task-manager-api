# ADR 0025: Data Retention and Account Deletion Policy

## Status
Accepted (Amended by [ADR 0026](./0026-owned-projects-on-account-deletion.md), [ADR 0028](./0028-erasure-and-backup-retention.md))

## Context

As Task Manager API moves from internal testing to real-user production, we must define clear, enforceable rules for:
1. **How long operational and security records are retained** in PostgreSQL and object storage.
2. **How user account deletion (`DELETE /api/v1/me`) and data export (`GET /api/v1/me/export`) work** without breaking shared project foreign keys or leaking other users' data.

---

## Decision

### 1. Data Retention Windows

| Data Category | Retention Window | Cleanup Mechanism / Notes |
| :--- | :--- | :--- |
| **Published `outbox_events`** (`status = 'published'`) | **7 days** after `processed_at` | Automated every `6h` via `task:cleanup_old_outbox_events` (`DeleteOldProcessedOutboxEvents`). Failed (`status = 'failed'`) rows are kept for operator inspection until manually resolved/pruned. |
| **`webhook_deliveries`** | **30 days** after `created_at` | Operational delivery attempt history; older rows may be pruned via scheduled maintenance. |
| **`audit_logs`** | **90 days** minimum | Security and compliance trail (`000013_audit_logs`). Must survive individual user deletion (attributed to anonymized user ID / `"Deleted User"`). |
| **`refresh_tokens`** | Until `expires_at` (7 days default), or **immediate** on logout / role change / account deletion | Automated every `6h` via `task:cleanup_expired_tokens`. |
| **`idempotency_keys`** | **24 hours** | Automated every `6h` via `task:cleanup_expired_idempotency_keys`. |
| **Soft-deleted `tasks` & `projects`** (`deleted_at IS NOT NULL`) | **30 days** grace period | Excluded from all active queries (`WHERE deleted_at IS NULL`); eligible for hard-purge + orphan S3 object cleanup after 30 days. |

---

### 2. Account Deletion Rules (`DELETE /api/v1/me`)

To protect against unauthorized account takeover and preserve referential integrity in collaborative projects:

1. **Re-authentication & Last-Admin Guard:**
   - Caller must supply their **current password** (`401 Unauthorized` on mismatch).
   - If the caller is the **last active `admin`**, deletion is rejected (`409 Conflict`) until another admin is promoted.

2. **Data Deleted / Revoked / Purged Immediately:**
   - **Authentication tokens:** All `refresh_tokens` belonging to the user are revoked/deleted immediately.
   - **Webhooks:** All `webhooks` owned by the user are deactivated/deleted so no further outbound deliveries are dispatched.
   - **Personal attachments:** Attachment DB rows owned by the user on personal tasks are removed (or marked for cleanup) and their S3/MinIO objects are enqueued for asynchronous deletion via `DistributeDeleteStorageObject`.
   - **Personal tasks & tags:** Personal tasks (`project_id IS NULL`) and personal tags are soft-deleted (`deleted_at = NOW()`) or deleted.

3. **Data Anonymized (Preserving Shared Referential Integrity):**
   - **`users` record:** Rather than `DELETE FROM users` (which would cascade-delete shared tasks/comments via `ON DELETE CASCADE` or violate `NOT NULL` foreign keys), the `users` row is **anonymized and soft-deleted** inside a single ACID transaction:
     - `email` → `deleted+<user_id>@deleted.invalid`
     - `full_name` → `"Deleted User"`
     - `password_hash` → unusable sentinel (never matches bcrypt)
     - `role` → `'user'`
     - `deleted_at` → `NOW()`
   - **Shared project tasks, comments, and `audit_logs`:** Remain intact for project collaborators and security auditing, attributed to `"Deleted User"` with zero PII retained.

---

### 3. Personal Data Export (`GET /api/v1/me/export`)

- Returns a JSON bundle containing **only** the authenticated user's own:
  - Profile (`id`, `email`, `full_name`, `role`, `created_at` — excluding `password_hash` and lockout internals)
  - Owned/member projects
  - Created/assigned tasks
  - Authored comments
- Strictly scoped by `user_id` (anti-IDOR) and protected by rate limiting.

---

## Consequences

### Positive
- Zero broken foreign keys or accidental deletion of collaborators' shared work when a user leaves.
- Clear PII erasure (`email`, `full_name`, `password_hash`, tokens, webhooks, personal attachments) while preserving `audit_logs` integrity.

### Negative / Trade-offs
- Anonymized `users` rows remain in PostgreSQL as tombstones (`deleted_at IS NOT NULL`) to satisfy foreign-key constraints on shared records.

---

## References
- [ADR 0020: Transactional Outbox Pattern](./0020-transactional-outbox-pattern.md)
- [ADR 0023: Admin Auditor Scope](./0023-admin-auditor-scope.md)
- [ADR 0026: Owned Projects Handling on Account Deletion](./0026-owned-projects-on-account-deletion.md)
