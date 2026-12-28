#!/usr/bin/env bash
set -euo pipefail

# Provision or update least-privilege PostgreSQL roles (taskmgr_app, backup_ro) from environment.
# Safe to run idempotently on fresh init (/docker-entrypoint-initdb.d) or existing DB volumes.
DB_NAME="${POSTGRES_DB:-${DB_NAME:-task_manager}}"
DB_ADMIN_USER="${POSTGRES_USER:-${DB_USER:-postgres}}"

APP_DB_USER="${APP_DB_USER:-taskmgr_app}"
APP_DB_PASSWORD="${APP_DB_PASSWORD:-}"

BACKUP_DB_USER="${BACKUP_DB_USER:-backup_ro}"
BACKUP_DB_PASSWORD="${BACKUP_DB_PASSWORD:-}"

validate_role_name() {
    local var_name="$1"
    local role_name="$2"
    if ! [[ "$role_name" =~ ^[a-z_][a-z0-9_]*$ ]]; then
        echo "Error: invalid ${var_name} '${role_name}'" >&2
        exit 1
    fi
}

validate_role_name "DB_ADMIN_USER" "$DB_ADMIN_USER"

if [[ -n "$APP_DB_PASSWORD" ]]; then
    validate_role_name "APP_DB_USER" "$APP_DB_USER"

    psql -v ON_ERROR_STOP=1 \
        --username "$DB_ADMIN_USER" \
        --dbname "$DB_NAME" \
        --set="admin_user=${DB_ADMIN_USER}" \
        --set="app_user=${APP_DB_USER}" \
        --set="app_password=${APP_DB_PASSWORD}" \
        --set="target_db=${DB_NAME}" <<'EOSQL'
SELECT format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'app_user', :'app_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'app_user')
\gexec

SELECT format('ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'app_user', :'app_password')
\gexec

SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'target_db', :'app_user')
\gexec

SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'app_user')
\gexec

SELECT format('GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %I', :'app_user')
\gexec

SELECT format('GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO %I', :'app_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I', :'admin_user', :'app_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO %I', :'admin_user', :'app_user')
\gexec

SELECT format('REVOKE ALL ON TABLE public.schema_migrations FROM %I', :'app_user')
WHERE to_regclass('public.schema_migrations') IS NOT NULL
\gexec

SELECT format('REVOKE UPDATE, DELETE ON TABLE public.audit_logs FROM %I', :'app_user')
WHERE to_regclass('public.audit_logs') IS NOT NULL
\gexec
EOSQL

    echo "==> [init-roles] Provisioned least-privilege app role '${APP_DB_USER}' on '${DB_NAME}'"
else
    echo "==> [init-roles] APP_DB_PASSWORD is empty; skipping login provisioning for '${APP_DB_USER}'"
fi

if [[ -n "$BACKUP_DB_PASSWORD" ]]; then
    validate_role_name "BACKUP_DB_USER" "$BACKUP_DB_USER"

    psql -v ON_ERROR_STOP=1 \
        --username "$DB_ADMIN_USER" \
        --dbname "$DB_NAME" \
        --set="admin_user=${DB_ADMIN_USER}" \
        --set="backup_user=${BACKUP_DB_USER}" \
        --set="backup_password=${BACKUP_DB_PASSWORD}" \
        --set="target_db=${DB_NAME}" <<'EOSQL'
SELECT format('CREATE ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'backup_user', :'backup_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'backup_user')
\gexec

SELECT format('ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L', :'backup_user', :'backup_password')
\gexec

SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'target_db', :'backup_user')
\gexec

SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('GRANT SELECT ON ALL TABLES IN SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT SELECT ON TABLES TO %I', :'admin_user', :'backup_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public GRANT SELECT ON SEQUENCES TO %I', :'admin_user', :'backup_user')
\gexec
EOSQL

    echo "==> [init-roles] Provisioned read-only backup role '${BACKUP_DB_USER}' on '${DB_NAME}'"
else
    echo "==> [init-roles] BACKUP_DB_PASSWORD is empty; skipping login provisioning for '${BACKUP_DB_USER}'"
fi
