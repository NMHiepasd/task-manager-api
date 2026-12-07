#!/usr/bin/env bash
set -euo pipefail

# Provision or update the read-only backup_ro PostgreSQL role from environment.
# Safe to run idempotently on fresh init (/docker-entrypoint-initdb.d) or existing DBs.
BACKUP_DB_USER="${BACKUP_DB_USER:-backup_ro}"
BACKUP_DB_PASSWORD="${BACKUP_DB_PASSWORD:-}"
DB_NAME="${POSTGRES_DB:-${DB_NAME:-task_manager}}"
DB_ADMIN_USER="${POSTGRES_USER:-${DB_USER:-postgres}}"

if [[ -z "$BACKUP_DB_PASSWORD" ]]; then
    echo "==> [init-backup-role] BACKUP_DB_PASSWORD is empty; skipping login provisioning for '${BACKUP_DB_USER}'"
    exit 0
fi

if ! [[ "$BACKUP_DB_USER" =~ ^[a-z_][a-z0-9_]*$ ]]; then
    echo "Error: invalid BACKUP_DB_USER '${BACKUP_DB_USER}'" >&2
    exit 1
fi

psql -v ON_ERROR_STOP=1 \
    --username "$DB_ADMIN_USER" \
    --dbname "$DB_NAME" \
    --set="backup_user=${BACKUP_DB_USER}" \
    --set="backup_password=${BACKUP_DB_PASSWORD}" \
    --set="target_db=${DB_NAME}" <<'EOSQL'
SELECT format('CREATE ROLE %I WITH LOGIN PASSWORD %L', :'backup_user', :'backup_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'backup_user')
\gexec

SELECT format('ALTER ROLE %I WITH LOGIN PASSWORD %L', :'backup_user', :'backup_password')
\gexec

SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'target_db', :'backup_user')
\gexec

SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('GRANT SELECT ON ALL TABLES IN SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO %I', :'backup_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO %I', :'backup_user')
\gexec

SELECT format('ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON SEQUENCES TO %I', :'backup_user')
\gexec
EOSQL

echo "==> [init-backup-role] Provisioned read-only role '${BACKUP_DB_USER}' on '${DB_NAME}'"
