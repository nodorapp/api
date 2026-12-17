-- +goose Up

-- ADR-0041: every date/time a client shows is stored as a UTC instant
-- (or, for a plain calendar date with no time-of-day, left unconverted)
-- and rendered in whichever IANA zone the viewer picked, not the
-- server's. NULL means "unset" — the client falls back to the browser/
-- OS's own configured zone (no geolocation permission involved either
-- way; reading the OS's configured zone needs none).
ALTER TABLE users ADD COLUMN timezone TEXT;

-- +goose Down

ALTER TABLE users DROP COLUMN timezone;
