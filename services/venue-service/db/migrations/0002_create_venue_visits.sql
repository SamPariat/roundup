-- 0002_create_venue_visits.sql
-- Venue visits made by squads during events, with a snapshot of the venue's
-- display fields so history renders without a provider call.

-- +goose Up
CREATE TABLE IF NOT EXISTS venue_visits
(
    id                 BIGSERIAL   PRIMARY KEY,
    squad_id           TEXT        NOT NULL,
    event_id           TEXT        NOT NULL,
    place_id           TEXT        NOT NULL,
    name               TEXT        NOT NULL,
    visited_at         TIMESTAMPTZ NOT NULL,
    avg_spend_in_paise BIGINT,
    address            TEXT        NOT NULL DEFAULT '',
    rating             REAL        NOT NULL DEFAULT 0,
    rating_count       INTEGER     NOT NULL DEFAULT 0,
    price_level        INTEGER     NOT NULL DEFAULT 0,
    photo_ref          TEXT        NOT NULL DEFAULT '',
    photo_width        INTEGER     NOT NULL DEFAULT 0,
    photo_height       INTEGER     NOT NULL DEFAULT 0,
    -- Google requires crediting the author wherever the photo is shown.
    photo_author_name  TEXT        NOT NULL DEFAULT '',
    photo_author_uri   TEXT        NOT NULL DEFAULT '',

    -- One visit per venue per event; starting with squad_id, it also serves a squad's history.
    CONSTRAINT uq_venue_visits UNIQUE (squad_id, event_id, place_id)
);

-- +goose Down
DROP TABLE IF EXISTS venue_visits;
