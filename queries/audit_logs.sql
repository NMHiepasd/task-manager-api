-- name: CreateAuditLog :one
INSERT INTO audit_logs (
    actor_id,
    action,
    target_id,
    metadata
) VALUES (
    $1, $2, $3, $4
) RETURNING *;

-- name: ListAuditLogsKeyset :many
SELECT * FROM audit_logs
WHERE (sqlc.narg('action')::varchar IS NULL OR action = sqlc.narg('action'))
  AND (sqlc.narg('actor_id')::uuid IS NULL OR actor_id = sqlc.narg('actor_id'))
  AND (sqlc.narg('target_id')::uuid IS NULL OR target_id = sqlc.narg('target_id'))
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL OR (created_at, id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $1;

-- name: PurgeExpiredAuditLogs :one
SELECT public.purge_expired_audit_logs(@retention_interval::interval, @batch_limit::int);
