DROP FUNCTION IF EXISTS public.purge_expired_audit_logs(interval, integer);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'audit_purger') THEN
        REVOKE ALL ON TABLE public.audit_logs FROM audit_purger;
        REVOKE USAGE ON SCHEMA public FROM audit_purger;
    END IF;

    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'taskmgr_app') THEN
        GRANT UPDATE, DELETE ON TABLE public.audit_logs TO taskmgr_app;
    END IF;
END
$$;
