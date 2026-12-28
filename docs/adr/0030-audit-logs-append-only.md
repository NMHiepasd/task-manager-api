# ADR 0030: Append-Only `audit_logs` with `audit_purger` `SECURITY DEFINER` Purge Function

## Status
Accepted (extends [ADR 0025](./0025-data-retention-and-account-deletion.md) and [ADR 0029](./0029-least-privilege-app-db-role.md))

## Context

[ADR 0029](./0029-least-privilege-app-db-role.md) moved the runtime `api`/`worker` database connection from the `postgres` superuser to the non-superuser `taskmgr_app` role, blocking DDL (`DROP`/`ALTER`), `COPY ... PROGRAM`, and `schema_migrations` tampering. However, under migration `000016`, `taskmgr_app` still held `UPDATE` and `DELETE` privileges on `public.audit_logs` so the background retention worker ([ADR 0025](./0025-data-retention-and-account-deletion.md)) could prune expired audit events.

That left an integrity gap: if an attacker compromises the API process or obtains the `taskmgr_app` connection string, they could execute `DELETE FROM audit_logs` or `UPDATE audit_logs SET ...` to erase or falsify forensic evidence of account takeovers, role escalations, or unlock events.

We need to enforce **append-only** semantics on `public.audit_logs` at the PostgreSQL privilege layer while still allowing scheduled retention cleanup of records older than the 90-day compliance floor—without introducing a separate privileged database login or external secret store.

---

## Decision

1. **Revoke Direct Mutation Privileges on `public.audit_logs` from `taskmgr_app`:**
   - Migration `000017_audit_logs_append_only.up.sql` executes `REVOKE UPDATE, DELETE ON TABLE public.audit_logs FROM taskmgr_app` (and `deploy/postgres/init-roles.sh` preserves this revocation on idempotent re-runs).
   - `taskmgr_app` retains only `SELECT` and `INSERT` on `public.audit_logs`. Any direct `UPDATE` or `DELETE` by `taskmgr_app` is rejected by PostgreSQL with `SQLSTATE 42501` (`permission denied`).

2. **Introduce a Dedicated Non-Superuser `audit_purger` (`NOLOGIN`) Role:**
   - Create `audit_purger` with `NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`.
   - Grant `audit_purger` strictly `USAGE ON SCHEMA public` and `SELECT, DELETE ON TABLE public.audit_logs`—no `INSERT`, `UPDATE`, `TRUNCATE`, or access to any other table.
   - Because `audit_purger` is `NOLOGIN`, no client can authenticate as `audit_purger` directly; it exists solely to own the purge function.

3. **Provide a Bounded `SECURITY DEFINER` Purge Function Owned by `audit_purger`:**
   - Create `public.purge_expired_audit_logs(p_interval interval, p_limit integer) RETURNS bigint` with:
     - `SECURITY DEFINER` and `OWNER TO audit_purger` (never owned by `postgres` superuser, so even a hypothetical bug inside the function cannot escalate beyond `SELECT, DELETE` on `public.audit_logs`).
     - `SET search_path = public, pg_temp` to eliminate search-path hijacking.
     - **Hard 90-day retention floor:** `GREATEST(COALESCE(p_interval, INTERVAL '90 days'), INTERVAL '90 days')` guarantees that even if a caller passes a shorter interval (e.g. `1 second`, `0`, or negative), rows newer than 90 days can never be purged.
     - **Batch limit guard:** Returns `0` for `p_limit IS NULL OR p_limit <= 0` and caps each invocation at `LEAST(p_limit, 10000)` to prevent long-held table locks and unbounded deletes.
   - Lock down function execution: `REVOKE ALL ON FUNCTION public.purge_expired_audit_logs(interval, integer) FROM PUBLIC;` followed by `GRANT EXECUTE ... TO taskmgr_app;`.

4. **Route Retention Worker Through `public.purge_expired_audit_logs`:**
   - Replace the raw `DELETE FROM audit_logs` query in `queries/audit_logs.sql` with `PurgeExpiredAuditLogs` calling `SELECT public.purge_expired_audit_logs(@retention_interval::interval, @batch_limit::int)`.
   - `ProcessCleanupRetentionData` invokes `PurgeExpiredAuditLogs` in batches and records deleted row counts in `retention_purged_rows_total{table="audit_logs"}`.

---

## Consequences

### Positive
- **Tamper-Resistant Audit Trail for Recent 90 Days:** Neither the API nor an attacker holding `taskmgr_app` credentials can `UPDATE` any audit log row or `DELETE` any audit log row younger than 90 days.
- **Minimal Blast Radius (`audit_purger` is Non-Superuser & `NOLOGIN`):** Avoiding a `postgres`-owned `SECURITY DEFINER` function eliminates superuser privilege-escalation risk inside the database.
- **Zero Extra Credentials or Infrastructure:** No new DB passwords or separate worker login are needed.

### Residual Risks & Accepted Trade-Offs
- **Shared Runtime Login (`api` & `worker`):** Because the HTTP API and embedded Asynq worker share the `taskmgr_app` login ([ADR 0029](./0029-least-privilege-app-db-role.md)), a compromised API process can still call `public.purge_expired_audit_logs(...)`. However, the database-enforced 90-day floor and `10,000`-row batch cap ensure recent forensic evidence (< 90 days) remains intact.
- **Historical Records (> 90 Days) & Superuser Access:** An attacker with `taskmgr_app` could trigger early purging of rows already older than 90 days (if `RETENTION_AUDIT_LOGS_DAYS` was configured > 90), and an attacker who compromises the `postgres` owner role (`MIGRATE_DB_URL`) can still alter privileges or tables. Protecting `MIGRATE_DB_URL` remains an operational boundary.

---

## References
- [ADR 0025: Data Retention and Account Deletion Policy](./0025-data-retention-and-account-deletion.md)
- [ADR 0029: Least-Privilege Application Database Role (`taskmgr_app`)](./0029-least-privilege-app-db-role.md)
- `migrations/000017_audit_logs_append_only.up.sql`
- `queries/audit_logs.sql`
