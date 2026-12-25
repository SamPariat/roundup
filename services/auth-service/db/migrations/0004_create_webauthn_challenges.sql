-- 0004_create_webauthn_challenges.sql
-- Challenges between a ceremony's begin and finish, and add-passkey tokens. A
-- row is used up by deleting it, so it can only be used once.

-- +goose Up
CREATE TABLE IF NOT EXISTS webauthn_challenges
(
    -- One lookup per finish or add-passkey token.
    token_hash BYTEA       PRIMARY KEY,
    kind       TEXT        NOT NULL CHECK (kind IN ('signup', 'login', 'recovery', 'add', 'add_token')),
    -- Null for a login, where the passkey says who it is. Not indexed: only
    -- locking someone out filters on it, rarely, and the table stays small.
    user_id    UUID,
    data       JSONB       NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Expired rows are deleted when a challenge is created, so no cron is needed.
CREATE INDEX IF NOT EXISTS idx_webauthn_challenges_expires ON webauthn_challenges (expires_at);

-- +goose Down
DROP TABLE IF EXISTS webauthn_challenges;
