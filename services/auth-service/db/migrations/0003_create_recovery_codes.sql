-- 0003_create_recovery_codes.sql
-- The one-time code that gets back into an account without a passkey. Only its
-- SHA-256 hash is stored. Every account has exactly one row, which is also what
-- transactions lock to take turns on the account.

-- +goose Up
CREATE TABLE IF NOT EXISTS recovery_codes
(
    -- One code per user.
    user_id    UUID        PRIMARY KEY,
    -- Unique: a recovery knows nothing but the code, so it is looked up by it.
    code_hash  BYTEA       NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS recovery_codes;
