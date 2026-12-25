-- 0001_create_users.sql
-- Stores user profiles. The ID comes from auth-service, which owns login, so it
-- has no default. A deleted user keeps the row, so the username is never reused.

-- +goose Up
CREATE TABLE IF NOT EXISTS users
(
    id         UUID        PRIMARY KEY,
    -- UNIQUE over every row, deleted users included: finds a user to add by
    -- username, and stops two people taking one name.
    username   TEXT        NOT NULL UNIQUE,
    name       TEXT        NOT NULL,
    avatar_url TEXT,
    deleted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS users;
