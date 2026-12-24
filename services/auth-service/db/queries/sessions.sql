-- name: CreateSession :one
-- Starts a login session for a user and returns its ID.
INSERT INTO sessions (user_id)
VALUES ($1)
RETURNING id;

-- name: CreateRefreshToken :exec
-- Stores the hash of a refresh token issued for a session. A repeated refresh
-- issues the same token again, which changes nothing.
INSERT INTO refresh_tokens (session_id, token_hash, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (token_hash) DO NOTHING;

-- name: GetRefreshToken :one
-- Looks a refresh token up by hash, with its session's user and revocation
-- state, so a refresh can be checked in one query.
SELECT rt.id, rt.session_id, s.user_id, rt.expires_at, rt.used_at, s.revoked_at, s.created_at AS session_created_at
FROM refresh_tokens rt
         JOIN sessions s ON s.id = rt.session_id
WHERE rt.token_hash = $1;

-- name: LockSession :exec
-- Makes rotations of one session take turns. Otherwise two of them can each
-- wait for a token row the other has locked.
SELECT 1
FROM sessions
WHERE id = $1
    FOR NO KEY UPDATE;

-- name: MarkRefreshTokenUsed :exec
-- Records when a refresh token was first used. A repeat changes nothing, so it
-- cannot extend the time a used token still works.
UPDATE refresh_tokens
SET used_at = NOW()
WHERE id = $1
  AND used_at IS NULL;

-- name: RevokeSession :exec
-- Ends a session; every refresh token in it stops working.
UPDATE sessions
SET revoked_at = NOW()
WHERE id = $1
  AND revoked_at IS NULL;

-- name: DeleteExpiredRefreshTokens :exec
-- Removes a session's expired tokens. Used tokens that have not expired stay:
-- they are how reuse is detected.
DELETE
FROM refresh_tokens
WHERE session_id = $1
  AND expires_at <= NOW();

-- name: RevokeUserSessions :exec
-- Ends every session of a user.
UPDATE sessions
SET revoked_at = NOW()
WHERE user_id = $1
  AND revoked_at IS NULL;
