-- name: CreateProject :one
INSERT INTO projects (
    owner_id,
    name,
    description,
    color
) VALUES (
    $1, $2, $3, $4
) RETURNING *;

-- name: GetProjectByID :one
SELECT * FROM projects
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1;

-- name: ListProjectsByOwner :many
SELECT * FROM projects
WHERE owner_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3;

-- name: ListProjectsKeyset :many
SELECT * FROM projects
WHERE owner_id = $1 AND deleted_at IS NULL
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL OR (created_at, id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $2;

-- name: CountProjectsByOwner :one
SELECT count(*) FROM projects
WHERE owner_id = $1 AND deleted_at IS NULL;

-- name: UpdateProject :one
UPDATE projects
SET
    name = $2,
    description = $3,
    color = $4,
    version = version + 1,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND owner_id = $5 AND version = $6 AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteProject :exec
UPDATE projects
SET deleted_at = CURRENT_TIMESTAMP
WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL;

-- name: ListProjectsByMember :many
SELECT p.id, p.owner_id, p.name, p.description, p.color, p.version, p.created_at, p.updated_at, p.deleted_at,
       pm.role AS member_role
FROM projects p
JOIN project_members pm ON pm.project_id = p.id
WHERE pm.user_id = $1 AND p.deleted_at IS NULL
ORDER BY p.created_at DESC, p.id DESC
LIMIT $2 OFFSET $3;

-- name: ListProjectsByMemberKeyset :many
SELECT p.id, p.owner_id, p.name, p.description, p.color, p.version, p.created_at, p.updated_at, p.deleted_at,
       pm.role AS member_role
FROM projects p
JOIN project_members pm ON pm.project_id = p.id
WHERE pm.user_id = $1 AND p.deleted_at IS NULL
  AND (sqlc.narg('cursor_created_at')::timestamptz IS NULL OR (p.created_at, p.id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid))
ORDER BY p.created_at DESC, p.id DESC
LIMIT $2;

-- name: CountProjectsByMember :one
SELECT count(*)
FROM projects p
JOIN project_members pm ON pm.project_id = p.id
WHERE pm.user_id = $1 AND p.deleted_at IS NULL;

-- name: ListOwnedSharedProjectsForUpdate :many
SELECT p.id, p.name
FROM projects p
WHERE p.owner_id = $1
  AND p.deleted_at IS NULL
  AND EXISTS (
      SELECT 1
      FROM project_members pm
      JOIN users u ON u.id = pm.user_id
      WHERE pm.project_id = p.id
        AND pm.user_id != $1
        AND u.deleted_at IS NULL
  )
ORDER BY p.created_at ASC, p.id ASC
FOR UPDATE OF p;

-- name: SoftDeleteSoloOwnedProjectsByUser :exec
UPDATE projects p
SET deleted_at = CURRENT_TIMESTAMP,
    updated_at = CURRENT_TIMESTAMP
WHERE p.owner_id = $1
  AND p.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM project_members pm
      JOIN users u ON u.id = pm.user_id
      WHERE pm.project_id = p.id
        AND pm.user_id != $1
        AND u.deleted_at IS NULL
  );

-- name: PurgeExpiredSoftDeletedProjects :execrows
-- soft-delete-ignored(projects): retention job intentionally hard-purges expired soft-deleted projects
DELETE FROM projects
WHERE id IN (
    SELECT p.id FROM projects p
    WHERE p.deleted_at IS NOT NULL
      AND p.deleted_at < @deleted_at
    LIMIT @batch_limit
);

