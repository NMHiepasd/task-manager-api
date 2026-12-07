# ADR 0026: Owned Projects Handling on Account Deletion

## Status
Accepted (Amends [ADR 0025](./0025-data-retention-and-account-deletion.md))

## Context

[ADR 0025](./0025-data-retention-and-account-deletion.md) defines account deletion (`DELETE /api/v1/me`) by anonymizing the `users` row (`deleted_at = NOW()`, `full_name = "Deleted User"`) to preserve referential integrity on shared tasks, comments, and `audit_logs`.

However, `projects.owner_id` references `users(id)` and `project_members` tracks collaborator roles (`owner`, `editor`, `viewer`). Under ADR 0025 alone, if a user who owns active projects deletes their account:
1. Their `users` row is anonymized, leaving active `projects` owned by `"Deleted User"`.
2. Collaborators (`editor` / `viewer`) are stuck in an **orphaned shared project** with no active `owner` to manage membership or delete the project.
3. Solo projects owned solely by the departing user remain `deleted_at IS NULL` indefinitely instead of entering the 30-day retention grace period.

We must define an explicit, safe policy for owned active projects (`projects.owner_id = user_id AND projects.deleted_at IS NULL`) when `DELETE /api/v1/me` is invoked.

---

## Decision

When a user calls `DELETE /api/v1/me`, active projects owned by that user are partitioned into **shared owned projects** and **solo owned projects**, handled inside the same ACID transaction:

1. **Shared Owned Projects (`project_members` has ≥ 1 other active user besides the owner) → Block with `409 Conflict`:**
   - Account deletion is **rejected** (`409 Conflict`, RFC 9457 Problem Details) if the user owns one or more active projects that still have other members.
   - The error response lists the blocking projects (`id` and `name` in `errors` / extension field) so the caller knows exactly which projects must be resolved (e.g., remove collaborators or delete the project) before deleting their account.
   - *Rationale:* Matches the existing `last active admin` guard in ADR 0025 and avoids silently promoting an `editor`/`viewer` to `owner` without explicit owner consent.

2. **Solo Owned Projects (no other members in `project_members`) → Auto Soft-Delete:**
   - Once no shared owned projects remain, any active projects owned solely by the departing user are **soft-deleted** (`deleted_at = NOW()`, `updated_at = NOW()`) within the account deletion transaction.
   - Tasks inside those solo projects and their attachments enter the standard 30-day grace period defined in ADR 0025 before hard-purge.

---

## Alternatives Considered

### Option A: Block `DELETE /api/v1/me` for *all* owned projects (including solo projects)
- **Rejected:** Forces users to manually delete every personal project before closing their account, creating unnecessary friction when no other collaborators are affected.

### Option B: Auto-transfer ownership to the longest-tenured `editor`
- **Rejected:** Unexpectedly elevates a collaborator's privileges without explicit owner approval, and still fails when a shared project only has `viewer` members (no `editor` exists).

---

## Consequences

### Positive
- Guarantees **zero orphaned shared projects** when an account is deleted.
- Keeps personal/solo project cleanup frictionless and aligned with ADR 0025's 30-day soft-delete retention window.
- Requires no new API endpoints during feature freeze.

### Negative / Risks
- **Mitigated Risk:** Users who want to leave a shared project without deleting it cannot auto-hand-off ownership until a dedicated ownership-transfer endpoint is added in a future release; currently they must remove members or delete the project first.
- **Concurrency:** The check-and-soft-delete runs inside the `WithTx` transaction in `UserService.DeleteAccount` to prevent race conditions between member addition and account deletion.

---

## References
- [ADR 0025: Data Retention and Account Deletion Policy](./0025-data-retention-and-account-deletion.md)
- [ADR 0014: Project Sharing and Collaboration RBAC](./0014-project-sharing-and-collaboration-rbac.md)
