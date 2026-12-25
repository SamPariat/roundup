-- 0001_create_saved_venues.sql
-- Venue favorites saved by squad members, with a snapshot of the venue's
-- display fields so the list renders without a provider call.

-- +goose Up
CREATE TABLE IF NOT EXISTS saved_venues
(
    id                BIGSERIAL   PRIMARY KEY,
    squad_id          TEXT        NOT NULL,
    user_id           TEXT        NOT NULL,
    place_id          TEXT        NOT NULL,
    name              TEXT        NOT NULL,
    saved_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    address           TEXT        NOT NULL DEFAULT '',
    rating            REAL        NOT NULL DEFAULT 0,
    rating_count      INTEGER     NOT NULL DEFAULT 0,
    price_level       INTEGER     NOT NULL DEFAULT 0,
    photo_ref         TEXT        NOT NULL DEFAULT '',
    photo_width       INTEGER     NOT NULL DEFAULT 0,
    photo_height      INTEGER     NOT NULL DEFAULT 0,
    -- Google requires crediting the author wherever the photo is shown.
    photo_author_name TEXT        NOT NULL DEFAULT '',
    photo_author_uri  TEXT        NOT NULL DEFAULT '',

    -- No duplicate favorites; starting with squad_id, it also serves a squad's list.
    CONSTRAINT uq_saved_venues UNIQUE (squad_id, user_id, place_id)
);

-- +goose Down
DROP TABLE IF EXISTS saved_venues;
