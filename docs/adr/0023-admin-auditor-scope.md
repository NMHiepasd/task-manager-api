# ADR 0023: Admin and Auditor Scope, Bootstrapping, and Endpoint Permission Matrix

## Status
Accepted (Refines and clarifies Part 2 of [ADR 0021](0021-account-lockout-and-advanced-rbac.md))

## Context

[ADR 0021](0021-account-lockout-and-advanced-rbac.md) introduced three global system roles (`admin`, `auditor`, `user`) and defined 10 permission constants in `internal/domain/role.go` (`RolePermissions`). However, several critical operational and security boundaries remained underspecified:

1. **Admin vs. Tenant/User Data Isolation**: ADR 0021 described `admin` as having "full control over system configurations", which could be misinterpreted as granting superuser read/write access to other users' private tasks, projects, comments, and attachments.
2. **Auditor Read-Only Boundary**: While `auditor` was defined as read-only, the exact set of endpoints accessible to `auditor` and the strict exclusion of business data needed formalization.
3. **Admin Bootstrapping & Last-Admin Safety**: There was no defined mechanism for creating the first `admin` account without exposing a privilege-escalation vector on public registration APIs, nor a safeguard preventing the last `admin` from demoting themselves.
4. **Unused Permission Constants**: Several constants in `domain.RolePermissions` (`users:read`, `users:manage`, `audit:read`, `tasks:read`, `tasks:write`, `projects:read`, `projects:write`) were not wired to any HTTP route in `internal/transport/http/router.go`.

---

## Decision

### 1. Admin Scope and Data Isolation
An `admin` is a **system operator**, not a superuser over other users' private workspace data:

- **Permitted Administrative Actions**:
  - Change user system roles via `PATCH /api/v1/admin/users/:id/role`.
  - Unlock locked user accounts via `POST /api/v1/admin/users/:id/unlock`.
  - Read system audit logs via `GET /api/v1/admin/audit/events`.
  - Read Prometheus system metrics via `GET /api/v1/system/metrics`.
- **No Cross-Tenant / Cross-User Task Bypass**:
  - An `admin` **cannot** read, edit, comment on, upload to, or delete another user's personal tasks, private projects, comments, attachments, or webhooks unless explicitly granted access via resource ownership or project membership (`owner`, `editor`, `viewer`) per [ADR 0018](0018-task-access-policy.md) and [ADR 0019](0019-webhook-management-policy.md).
  - System-level `role = "admin"` never bypasses `authz.Can(...)` or project membership checks.

### 2. Auditor Scope (Strictly Read-Only)
An `auditor` is a **compliance and observability observer** with **zero write privileges**:

- **Permitted Read Scope**:
  - **Audit Logs**: `GET /api/v1/admin/audit/events` (`audit:read`).
  - **System Metrics**: `GET /api/v1/system/metrics` (`system:metrics`).
  - **Own Profile & Health**: `GET /api/v1/users/me`, `GET /healthz`, `GET /readyz`.
  - **Webhook Inspection (Read-Only)**: `GET /api/v1/webhooks`, `GET /api/v1/webhooks/:id`, `GET /api/v1/webhooks/:id/deliveries` (`webhooks:read`, scoped by resource authorization).
- **Explicitly Prohibited**:
  - Any state-mutating endpoint (`POST`, `PUT`, `PATCH`, `DELETE`), including role changes, account unlocks, webhook mutations, and task/project/tag operations (`403 Forbidden`).
  - Reading private tasks, projects, tags, comments, or attachments (`403 Forbidden`).

### 3. First Admin Bootstrapping & Last-Admin Protection
- **CLI-Only Provisioning (No Public API)**:
  - `POST /api/v1/auth/register` always creates accounts with `role = 'user'` and never accepts a role parameter.
  - Promoting an account to `admin` for initial bootstrap or emergency recovery is performed exclusively out-of-band via the operator CLI (`cmd/tools/create-admin --email <email>`).
  - The CLI operates on an **existing** user record identified by email and **never** accepts a password as a command-line argument (preventing secret exposure in shell history or process listings).
- **Last-Admin Invariant**:
  - `PATCH /api/v1/admin/users/:id/role` must reject any request that would demote the **last remaining `admin`** (`role` changing from `admin` to `user` or `auditor` when `COUNT(*) WHERE role = 'admin' <= 1`) with `409 Conflict`.
  - The count check and role update must execute atomically inside a database transaction to prevent concurrent demotion races.
- **Session Revocation on Role Change**:
  - Updating a user's role immediately revokes all active refresh tokens for that user so stale role claims cannot be refreshed, and records an entry in `audit_logs`.

### 4. Endpoint-to-Permission Matrix & Unused Constants Disposition
Every constant in `internal/domain/role.go` (`RolePermissions`) must map to at least one real HTTP endpoint in `internal/transport/http/router.go`, or be removed:

| Permission Constant | Disposition | Mapped Endpoint(s) | Allowed Roles |
| :--- | :--- | :--- | :--- |
| `users:read` | **Remove** | *(None — no user directory endpoint exists; `/users/me` is self-service for all authenticated users)* | — |
| `users:manage` | **Assign (S2, S3)** | `PATCH /api/v1/admin/users/:id/role`, `POST /api/v1/admin/users/:id/unlock` | `admin` |
| `audit:read` | **Assign (S4)** | `GET /api/v1/admin/audit/events` | `admin`, `auditor` |
| `system:metrics` | **Active** | `GET /api/v1/system/metrics` | `admin`, `auditor` |
| `webhooks:read` | **Active** | `GET /api/v1/webhooks`, `GET /api/v1/webhooks/:id`, `GET /api/v1/webhooks/:id/deliveries` | `admin`, `auditor`, `user` |
| `webhooks:manage` | **Active** | `POST /api/v1/webhooks`, `PATCH /api/v1/webhooks/:id`, `DELETE /api/v1/webhooks/:id`, `POST /api/v1/webhooks/:id/test` | `admin`, `user` |
| `tasks:read` | **Assign (S2/S5)** | `GET /api/v1/tasks`, `GET /api/v1/tasks/:id`, `GET /api/v1/tasks/:id/comments`, `GET /api/v1/tasks/:id/attachments`, `GET /api/v1/tasks/:id/attachments/:attachmentId`, `GET /api/v1/projects/:id/tasks`, `GET /api/v1/tags` | `admin`, `user` |
| `tasks:write` | **Assign (S2/S5)** | `POST/PUT/PATCH/DELETE /api/v1/tasks*`, `POST/PATCH/DELETE /api/v1/tasks/:id/comments*`, `POST/DELETE /api/v1/tasks/:id/attachments*`, `POST/DELETE /api/v1/tags*` | `admin`, `user` |
| `projects:read` | **Assign (S2/S5)** | `GET /api/v1/projects`, `GET /api/v1/projects/:id`, `GET /api/v1/projects/:id/members` | `admin`, `user` |
| `projects:write` | **Assign (S2/S5)** | `POST/PUT/PATCH/DELETE /api/v1/projects*`, `POST/PATCH/DELETE /api/v1/projects/:id/members*` | `admin`, `user` |

Public and self-service endpoints (`POST /api/v1/auth/*`, `GET /api/v1/users/me`, `GET /healthz`, `GET /readyz`) do not require a `RolePermissions` capability constant (`auth/*` and health endpoints are unauthenticated; `/users/me` requires `AuthMiddleware` only).

---

## Consequences

### Positive
- **Least Privilege & Privacy**: Administrators manage accounts and security without gaining silent access to user tasks or private project content.
- **No Dead Permissions**: Removing `users:read` and wiring the remaining 9 constants to real routes prevents drift between `RolePermissions` and `router.go`.
- **Safe Operations**: CLI-only admin bootstrapping and transactional last-admin protection prevent both privilege escalation and accidental administrative lockout.

### Negative & Mitigations
- **No Admin User Directory Endpoint**: Without `GET /api/v1/users`, admins must know the target user's ID (or look it up via audit/DB) to change roles or unlock accounts.
  - *Mitigation*: Acceptable for v1.2.1 minimal administration; a paginated `/api/v1/admin/users` directory can be added in a future release if needed.
