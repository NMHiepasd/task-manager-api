-- name: CreateUser :one
INSERT INTO users (
    email,
    password_hash,
    full_name,
    role
) VALUES (
    $1, $2, $3, $4
) RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE lower(email) = lower($1) AND deleted_at IS NULL
LIMIT 1;

-- name: ListUsers :many
SELECT * FROM users
WHERE deleted_at IS NULL
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: UpdateUser :one
UPDATE users
SET
    full_name = COALESCE($2, full_name),
    role = COALESCE($3, role),
    version = version + 1,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND version = $4 AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteUser :exec
UPDATE users
SET deleted_at = CURRENT_TIMESTAMP
WHERE id = $1 AND deleted_at IS NULL;

-- name: RecordFailedLogin :one
UPDATE users
SET failed_login_attempts = CASE
        WHEN last_failed_login_at IS NULL
          OR last_failed_login_at < CURRENT_TIMESTAMP - make_interval(secs => sqlc.arg(window_seconds)::double precision)
          OR (locked_until IS NOT NULL AND locked_until <= CURRENT_TIMESTAMP)
        THEN 1
        ELSE failed_login_attempts + 1
    END,
    last_failed_login_at = CURRENT_TIMESTAMP,
    locked_until = CASE
        WHEN (
            CASE
                WHEN last_failed_login_at IS NULL
                  OR last_failed_login_at < CURRENT_TIMESTAMP - make_interval(secs => sqlc.arg(window_seconds)::double precision)
                  OR (locked_until IS NOT NULL AND locked_until <= CURRENT_TIMESTAMP)
                THEN 1
                ELSE failed_login_attempts + 1
            END
        ) >= sqlc.arg(threshold)::int
        THEN CURRENT_TIMESTAMP + make_interval(secs => sqlc.arg(duration_seconds)::double precision)
        ELSE NULL
    END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING failed_login_attempts, locked_until;

-- name: ResetFailedLogin :exec
UPDATE users
SET failed_login_attempts = 0,
    locked_until = NULL,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND deleted_at IS NULL;

-- name: GetUserByIDForUpdate :one
SELECT * FROM users
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1
FOR UPDATE;

-- name: ListActiveAdminIDsForUpdate :many
SELECT id FROM users
WHERE role = 'admin' AND deleted_at IS NULL
FOR UPDATE;

-- name: UpdateUserRole :one
UPDATE users
SET role = $2,
    version = version + 1,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: AnonymizeAndDeleteUser :exec
UPDATE users
SET email = 'deleted+' || id::text || '@deleted.invalid',
    password_hash = '!deleted!',
    full_name = 'Deleted User',
    role = 'user',
    failed_login_attempts = 0,
    locked_until = NULL,
    version = version + 1,
    updated_at = CURRENT_TIMESTAMP,
    deleted_at = CURRENT_TIMESTAMP
WHERE id = $1 AND deleted_at IS NULL;

-- name: DeactivateUserWebhooks :exec
UPDATE webhooks
SET is_active = false,
    updated_at = CURRENT_TIMESTAMP
WHERE user_id = $1 AND is_active = true;

-- name: SoftDeletePersonalTasksByUser :exec
UPDATE tasks
SET deleted_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE creator_id = $1 AND project_id IS NULL AND deleted_at IS NULL;

-- name: DeletePersonalTaskAttachmentsByUser :many
DELETE FROM task_attachments ta
USING tasks t
WHERE ta.task_id = t.id
  AND t.creator_id = $1
  AND t.project_id IS NULL
RETURNING ta.storage_key;

-- name: DeleteUserTags :exec
DELETE FROM tags
WHERE user_id = $1;

-- name: ExportUserProjects :many
SELECT DISTINCT p.*
FROM projects p
LEFT JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1
WHERE p.deleted_at IS NULL
  AND (p.owner_id = $1 OR pm.user_id = $1)
ORDER BY p.created_at DESC;

-- name: ExportUserTasks :many
SELECT *
FROM tasks
WHERE deleted_at IS NULL
  AND (creator_id = $1 OR assignee_id = $1)
ORDER BY created_at DESC;

-- name: ExportUserComments :many
-- Policy: exclude comments on soft-deleted tasks or soft-deleted projects to stay consistent with ExportUserTasks and ExportUserProjects.
SELECT tc.*
FROM task_comments tc
JOIN tasks t ON t.id = tc.task_id
LEFT JOIN projects p ON p.id = t.project_id
WHERE tc.user_id = $1
  AND t.deleted_at IS NULL
  AND (t.project_id IS NULL OR p.deleted_at IS NULL)
ORDER BY tc.created_at DESC;

