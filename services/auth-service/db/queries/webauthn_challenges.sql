-- name: CreateChallenge :exec
-- Stores an issued challenge under the hash of its token.
INSERT INTO webauthn_challenges (token_hash, kind, user_id, data, expires_at)
VALUES ($1, $2, $3, $4, $5);

-- name: GetChallenge :one
-- Looks a challenge up by its token's hash.
SELECT *
FROM webauthn_challenges
WHERE token_hash = $1;

-- name: UseChallenge :execrows
-- Uses a challenge up by deleting it. Of two concurrent callers, one gets 0 rows.
DELETE
FROM webauthn_challenges
WHERE token_hash = $1
  AND kind = $2;

-- name: DeleteUserChallenges :exec
-- Removes every challenge and add-passkey token of a user.
DELETE
FROM webauthn_challenges
WHERE user_id = $1;

-- name: DeleteExpiredChallenges :exec
-- Removes expired rows. Rows another transaction holds are skipped, not waited
-- for, so this cleanup can never deadlock a login.
DELETE
FROM webauthn_challenges
WHERE token_hash IN (SELECT token_hash
                     FROM webauthn_challenges
                     WHERE expires_at <= NOW()
                         FOR UPDATE SKIP LOCKED);
