-- 0005_create_squad_invites.sql
-- Links that let someone join a squad. Only the SHA-256 of a link's token is
-- stored, so the table cannot be used to join.

-- +goose Up
CREATE TABLE IF NOT EXISTS squad_invites
(
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    squad_id   UUID        NOT NULL REFERENCES squads (id) ON DELETE CASCADE,
    -- UNIQUE: opening a link looks the invite up by this hash.
    token_hash BYTEA       NOT NULL UNIQUE,
    created_by UUID        NOT NULL REFERENCES users (id),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Revoking all of a squad's links, and the cascade when a squad is deleted.
CREATE INDEX IF NOT EXISTS idx_squad_invites_squad ON squad_invites (squad_id);

-- +goose Down
DROP TABLE IF EXISTS squad_invites;
