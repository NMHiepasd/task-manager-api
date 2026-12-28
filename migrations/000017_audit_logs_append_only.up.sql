-- Enforce append-only semantics on public.audit_logs for taskmgr_app and
-- provide a bounded SECURITY DEFINER purge function owned by non-superuser
-- NOLOGIN role audit_purger (ADR-0030).

REVOKE UPDATE, DELETE ON TABLE public.audit_logs FROM taskmgr_app;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'audit_purger') THEN
        CREATE ROLE audit_purger NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
    END IF;
END
$$;

GRANT USAGE ON SCHEMA public TO audit_purger;
GRANT SELECT, DELETE ON TABLE public.audit_logs TO audit_purger;

CREATE OR REPLACE FUNCTION public.purge_expired_audit_logs(
    p_interval interval,
    p_limit integer
)
RETURNS bigint
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = public, pg_temp
AS $$
DECLARE
    v_effective_interval interval;
    v_effective_limit integer;
    v_deleted bigint;
BEGIN
    IF p_limit IS NULL OR p_limit <= 0 THEN
        RETURN 0;
    END IF;

    v_effective_interval := GREATEST(COALESCE(p_interval, INTERVAL '90 days'), INTERVAL '90 days');
    v_effective_limit := LEAST(p_limit, 10000);

    WITH expired AS (
        SELECT id
        FROM public.audit_logs
        WHERE created_at < NOW() - v_effective_interval
        ORDER BY created_at ASC, id ASC
        LIMIT v_effective_limit
    )
    DELETE FROM public.audit_logs a
    USING expired e
    WHERE a.id = e.id;

    GET DIAGNOSTICS v_deleted = ROW_COUNT;
    RETURN v_deleted;
END;
$$;

ALTER FUNCTION public.purge_expired_audit_logs(interval, integer) OWNER TO audit_purger;
REVOKE ALL ON FUNCTION public.purge_expired_audit_logs(interval, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.purge_expired_audit_logs(interval, integer) TO taskmgr_app;
