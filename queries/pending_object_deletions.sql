-- name: InsertPendingObjectDeletions :execrows
INSERT INTO pending_object_deletions (storage_key)
SELECT unnest(@storage_keys::text[])
ON CONFLICT (storage_key) DO NOTHING;

-- name: ListAllPendingObjectDeletions :many
SELECT id, storage_key, attempts, last_error, created_at, next_retry_at
FROM pending_object_deletions
ORDER BY created_at ASC;
