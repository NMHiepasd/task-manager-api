DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'taskmgr_app') THEN
        ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
            REVOKE USAGE, SELECT ON SEQUENCES FROM taskmgr_app;
        ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
            REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM taskmgr_app;
        REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM taskmgr_app;
        REVOKE ALL ON ALL TABLES IN SCHEMA public FROM taskmgr_app;
        REVOKE USAGE ON SCHEMA public FROM taskmgr_app;
        EXECUTE format('REVOKE CONNECT ON DATABASE %I FROM taskmgr_app', current_database());
    END IF;
END
$$;
