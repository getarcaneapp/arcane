-- +goose Up
ALTER TABLE users ADD COLUMN IF NOT EXISTS backdrop_hash text;
CREATE TABLE IF NOT EXISTS user_backdrops (
    user_id text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    data bytea NOT NULL,
    mime_type text NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS user_backdrops;
ALTER TABLE users DROP COLUMN IF EXISTS backdrop_hash;
