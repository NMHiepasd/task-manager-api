-- name: InsertPendingObjectDeletions :execrows
INSERT INTO pending_object_deletions (storage_key)
SELECT unnest(@storage_keys::text[])
ON CONFLICT (storage_key) DO NOTHING;

-- name: ListAllPendingObjectDeletions :many
SELECT id, storage_key, attempts, last_error, created_at, next_retry_at
FROM pending_object_deletions
ORDER BY created_at ASC;

-- name: ClaimPendingObjectDeletions :many
UPDATE pending_object_deletions
SET next_retry_at = CURRENT_TIMESTAMP + INTERVAL '5 minutes'
WHERE id IN (
    SELECT p.id
    FROM pending_object_deletions p
    WHERE p.attempts < @max_attempts
      AND p.next_retry_at <= CURRENT_TIMESTAMP
    ORDER BY p.next_retry_at ASC, p.created_at ASC
    LIMIT @batch_limit
    FOR UPDATE SKIP LOCKED
)
RETURNING id, storage_key, attempts, last_error, created_at, next_retry_at;

-- name: DeletePendingObjectDeletion :exec
DELETE FROM pending_object_deletions
WHERE id = $1;

-- name: MarkPendingObjectDeletionFailed :exec
UPDATE pending_object_deletions
SET attempts = attempts + 1,
    last_error = $2,
    next_retry_at = $3
WHERE id = $1;

-- name: CountExhaustedPendingObjectDeletions :one
SELECT COUNT(*)::bigint
FROM pending_object_deletions
WHERE attempts >= @max_attempts;
