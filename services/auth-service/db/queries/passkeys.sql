-- name: ListPasskeys :many
-- A user's passkeys, oldest first.
SELECT *
FROM passkeys
WHERE user_id = $1
ORDER BY created_at, id;

-- name: CreatePasskey :one
-- Stores a verified passkey.
INSERT INTO passkeys (credential_id, user_id, credential)
VALUES ($1, $2, $3)
RETURNING *;

-- name: UsePasskey :execrows
-- Records a login with a passkey and its new sign count. Returns 0 rows if the
-- passkey was removed since it was verified.
UPDATE passkeys
SET credential   = $3,
    last_used_at = NOW()
WHERE credential_id = $1
  AND user_id = $2;

-- name: DeletePasskey :execrows
-- Removes one passkey, only for its owner.
DELETE
FROM passkeys
WHERE id = $1
  AND user_id = $2;

-- name: CountPasskeys :one
-- How many passkeys a user has left.
SELECT COUNT(*)
FROM passkeys
WHERE user_id = $1;

-- name: DeletePasskeys :exec
-- Removes every passkey of a user.
DELETE
FROM passkeys
WHERE user_id = $1;
