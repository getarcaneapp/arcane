-- +goose Up
ALTER TABLE users ADD COLUMN backdrop_hash TEXT;
CREATE TABLE user_backdrops (
    user_id TEXT PRIMARY KEY,
    data BLOB NOT NULL,
    mime_type TEXT NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE user_backdrops;
ALTER TABLE users DROP COLUMN backdrop_hash;
