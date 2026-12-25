-- 0002_create_passkeys.sql
-- The passkeys that log in to an account. An account can hold several, one per
-- phone or password manager.

-- +goose Up
CREATE TABLE IF NOT EXISTS passkeys
(
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Unique: finds the passkey on a login and stops one being registered twice.
    credential_id BYTEA       NOT NULL UNIQUE,
    user_id       UUID        NOT NULL,
    -- The WebAuthn library's record: public key, sign count and flags.
    credential    JSONB       NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at  TIMESTAMPTZ
);

-- Login, the settings list, recovery and deletion all read a user's passkeys.
CREATE INDEX IF NOT EXISTS idx_passkeys_user ON passkeys (user_id);

-- +goose Down
DROP TABLE IF EXISTS passkeys;
