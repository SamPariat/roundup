-- name: CreateUser :one
-- Creates a user. Returns no row if the ID or the username is already used;
-- the constraints decide, so two racing requests cannot both win.
INSERT INTO users (id, username, name)
VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: GetUserByID :one
-- Returns an active (not soft-deleted) user by ID.
SELECT *
FROM users
WHERE id = $1
  AND deleted_at IS NULL;

-- name: GetUserByIDWithDeleted :one
-- Returns a user by ID, deleted or not, for retries of a create or a delete.
SELECT *
FROM users
WHERE id = $1;

-- name: GetUserByUsername :one
-- Returns the active user with this username.
SELECT *
FROM users
WHERE username = $1
  AND deleted_at IS NULL;

-- name: IsUsernameTaken :one
-- Deleted users count: their usernames are never reused.
SELECT EXISTS (SELECT 1 FROM users WHERE username = $1);

-- name: UpdateUserProfile :one
-- Updates the given profile fields; a NULL argument leaves that column as is.
UPDATE users
SET name       = COALESCE(sqlc.narg('name'), name),
    avatar_url = COALESCE(sqlc.narg('avatar_url'), avatar_url),
    updated_at = NOW()
WHERE id = sqlc.arg('id')
  AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteUser :execrows
-- Marks a user deleted. The row stays, so the username is never reused.
UPDATE users
SET deleted_at = NOW(),
    updated_at = NOW()
WHERE id = $1
  AND deleted_at IS NULL;
