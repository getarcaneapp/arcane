-- +goose Up
CREATE TABLE IF NOT EXISTS enrollment_tokens (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    token_encrypted TEXT NOT NULL,
    environment_id  TEXT,
    max_uses        INTEGER,
    use_count       INTEGER NOT NULL DEFAULT 0,
    last_used_at    DATETIME,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_enrollment_tokens_environment_id ON enrollment_tokens(environment_id) WHERE environment_id IS NOT NULL;
ALTER TABLE environments ADD COLUMN enrollment_request_hash TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_environments_enrollment_request_hash ON environments(enrollment_request_hash) WHERE enrollment_request_hash IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_environments_enrollment_request_hash;
ALTER TABLE environments DROP COLUMN enrollment_request_hash;
DROP TABLE IF EXISTS enrollment_tokens;
