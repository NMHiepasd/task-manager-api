-- name: CreateTaskAttachment :one
INSERT INTO task_attachments (
    task_id,
    user_id,
    file_name,
    file_size,
    content_type,
    storage_key
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: GetTaskAttachmentByID :one
SELECT * FROM task_attachments
WHERE id = $1 LIMIT 1;

-- name: ListTaskAttachmentsByTaskID :many
SELECT * FROM task_attachments
WHERE task_id = $1
ORDER BY created_at ASC;

-- name: DeleteTaskAttachment :exec
DELETE FROM task_attachments
WHERE id = $1 AND task_id = $2;

-- name: CountAttachmentsByTaskID :one
SELECT COUNT(*)::bigint FROM task_attachments
WHERE task_id = $1;

-- name: GetTotalAttachmentSizeByUserID :one
SELECT COALESCE(SUM(file_size), 0)::bigint FROM task_attachments
WHERE user_id = $1;

-- name: LockTaskAttachmentUpload :exec
SELECT pg_advisory_xact_lock($1);

-- name: ListAttachmentKeysForExpiredTasks :many
-- soft-delete-ignored(tasks): retention job lists MinIO attachment keys for expired soft-deleted tasks
-- soft-delete-ignored(projects): retention job lists MinIO attachment keys for tasks in expired soft-deleted projects
SELECT ta.id, ta.storage_key
FROM task_attachments ta
JOIN tasks t ON t.id = ta.task_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE ((t.deleted_at IS NOT NULL AND t.deleted_at < @deleted_at)
   OR (p.deleted_at IS NOT NULL AND p.deleted_at < @deleted_at))
  AND ta.id > @cursor_id
ORDER BY ta.id ASC
LIMIT @batch_limit;

