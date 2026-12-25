-- name: CreateRecoveryCode :exec
-- Stores the hash of a new account's recovery code.
INSERT INTO recovery_codes (user_id, code_hash)
VALUES ($1, $2);

-- name: GetRecoveryCodeUser :one
-- Whose code this is.
SELECT user_id
FROM recovery_codes
WHERE code_hash = $1;

-- name: LockAccount :one
-- Makes transactions on one account's credentials take turns. No row means
-- there is no account.
SELECT user_id
FROM recovery_codes
WHERE user_id = $1
    FOR UPDATE;

-- name: ReplaceRecoveryCode :execrows
-- Swaps a used code for a new one, and locks the account like LockAccount.
-- Returns 0 rows if the old code was already replaced.
UPDATE recovery_codes
SET code_hash  = sqlc.arg(new_hash),
    created_at = NOW()
WHERE user_id = sqlc.arg(user_id)
  AND code_hash = sqlc.arg(old_hash);

-- name: DeleteRecoveryCode :exec
-- Removes a user's code, and with it the account.
DELETE
FROM recovery_codes
WHERE user_id = $1;
