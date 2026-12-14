-- Create least-privilege application runtime role (ADR-0029).
-- Password and LOGIN privilege are provisioned out-of-band via environment
-- (deploy/postgres/init-roles.sh) so credentials are never committed.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'taskmgr_app') THEN
        CREATE ROLE taskmgr_app NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
    END IF;
END
$$;

DO $$
BEGIN
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO taskmgr_app', current_database());
END
$$;

GRANT USAGE ON SCHEMA public TO taskmgr_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO taskmgr_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO taskmgr_app;

ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO taskmgr_app;
ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO taskmgr_app;

DO $$
BEGIN
    IF to_regclass('public.schema_migrations') IS NOT NULL THEN
        REVOKE ALL ON TABLE public.schema_migrations FROM taskmgr_app;
    END IF;
END
$$;
