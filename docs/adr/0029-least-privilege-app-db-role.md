# ADR 0029: Least-Privilege Application Database Role (`taskmgr_app`)

## Status
Accepted

## Context

Previously, the API server (`cmd/api`) and embedded Asynq background workers connected to PostgreSQL using the `postgres` superuser role (`DB_URL`), the same role that owns all tables in `public` and executes schema migrations. While `backup` was already isolated to a read-only `backup_ro` role ([ADR 0024](./0024-backup-and-recovery-policy.md), migration `000014`), the internet-facing application runtime still held full superuser and DDL ownership privileges.

Running an internet-facing application as a PostgreSQL superuser / schema owner widens the blast radius of any SQL injection, compromised dependency, or leaked runtime connection string:

1. **Arbitrary OS Command Execution (`COPY ... PROGRAM`):** A superuser (or member of `pg_execute_server_program`) can execute shell commands on the database container via `COPY ... TO/FROM PROGRAM`, turning a database compromise into container code execution.
2. **Destructive Schema & Migration Tampering (`DROP`, `ALTER`, `schema_migrations`):** A table owner or superuser can `DROP TABLE`, `ALTER TABLE`, create malicious triggers/functions, or corrupt `schema_migrations` to break future deployments.
3. **Credential Harvesting (`pg_authid`):** A superuser can query `pg_authid` to extract password hashes for all database roles (including `postgres` and `backup_ro`).

We need a least-privilege runtime database role that allows normal CRUD operations on business tables while blocking superuser capabilities, DDL mutations, and migration metadata tampering—without adding external secret-management infrastructure.

---

## Decision

1. **Introduce Non-Superuser, Non-Owner Runtime Role (`taskmgr_app`):**
   - Migration `000016_create_taskmgr_app_role.up.sql` creates `taskmgr_app` with `NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE` (matching the credential-free migration pattern established for `backup_ro` in `000014_create_backup_ro_role.up.sql`).
   - Grant strictly the minimum runtime privileges required by application queries:
     - `CONNECT` on the current database.
     - `USAGE` on schema `public` (no `CREATE` on `public`).
     - `SELECT, INSERT, UPDATE, DELETE` on existing tables in `public`.
     - `USAGE, SELECT` on existing sequences in `public`.
     - `ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public` granting `SELECT, INSERT, UPDATE, DELETE` on future tables and `USAGE, SELECT` on future sequences created by `postgres`.
   - Explicitly execute `REVOKE ALL ON TABLE public.schema_migrations FROM taskmgr_app` (when `public.schema_migrations` exists) so the application runtime cannot read or mutate migration state.

2. **Retain `postgres` as Schema Owner and Migration Role:**
   - Schema ownership and DDL migrations remain under `postgres` via a dedicated `MIGRATE_DB_URL` (wired in follow-up rollout `S2`).
   - Keeping `postgres` as owner avoids introducing a third migration-only role while ensuring `taskmgr_app` is never the owner of any table, sequence, or function.

3. **Out-of-Band Credential Provisioning:**
   - Following the `backup_ro` pattern, `000016` never embeds passwords in SQL. `LOGIN` and password assignment are provisioned idempotently out-of-band via environment variables and an init script (`deploy/postgres/init-roles.sh`, Task S2).

---

## Consequences

### Positive
- **Blocks Superuser Escalation:** `taskmgr_app` cannot execute `COPY ... PROGRAM`, load C extensions, alter server settings, or read `pg_authid`.
- **Blocks DDL & Migration Tampering:** Because `taskmgr_app` does not own any tables and lacks `CREATE` on `public`, PostgreSQL rejects `DROP TABLE`, `ALTER TABLE`, `TRUNCATE`, and any access to `schema_migrations` with `permission denied`.
- **Forward-Compatible with Future Migrations:** `ALTER DEFAULT PRIVILEGES FOR ROLE postgres` automatically grants DML privileges on new business tables created by future migrations, while `S3` integration tests running as `taskmgr_app` will catch any missing grant immediately.

### Residual Risks & Accepted Trade-Offs
- **Shared Runtime Login (`api` & `worker`):** The HTTP API and embedded Asynq worker share the single `taskmgr_app` login rather than maintaining separate per-component database roles. This keeps single-node operational complexity low, at the cost that a compromised API process shares the worker's DB privileges (and vice versa).
- **Environment-Variable Credentials:** Role passwords (`DB_URL` / `MIGRATE_DB_URL`) remain static environment variables rather than short-lived dynamic credentials from Vault/KMS, consistent with the zero-infrastructure-cost single-node Docker Compose scope.
- **Audit Log Mutation Window (Closed in `000017`):** Under `000016`, `taskmgr_app` temporarily retains `UPDATE`/`DELETE` on `public.audit_logs` alongside other business tables; migration `000017` (ADR-0030) will revoke those privileges and enforce append-only semantics with a dedicated `audit_purger` `SECURITY DEFINER` function.

---

## References
- [ADR 0024: Backup and Disaster Recovery Policy](./0024-backup-and-recovery-policy.md)
- `migrations/000014_create_backup_ro_role.up.sql`
- `migrations/000016_create_taskmgr_app_role.up.sql`
