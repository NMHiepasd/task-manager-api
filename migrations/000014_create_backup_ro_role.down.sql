DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'backup_ro') THEN
        ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT ON SEQUENCES FROM backup_ro;
        ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT ON TABLES FROM backup_ro;
        REVOKE SELECT ON ALL SEQUENCES IN SCHEMA public FROM backup_ro;
        REVOKE SELECT ON ALL TABLES IN SCHEMA public FROM backup_ro;
        REVOKE USAGE ON SCHEMA public FROM backup_ro;
        EXECUTE format('REVOKE CONNECT ON DATABASE %I FROM backup_ro', current_database());
    END IF;
END
$$;
