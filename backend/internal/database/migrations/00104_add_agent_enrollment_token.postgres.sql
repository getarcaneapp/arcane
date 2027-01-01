-- +goose Up
CREATE TABLE IF NOT EXISTS enrollment_tokens (
    id text PRIMARY KEY,
    name text NOT NULL,
    token_hash text NOT NULL UNIQUE,
    token_encrypted text NOT NULL,
    environment_id text,
    max_uses integer,
    use_count integer DEFAULT 0 NOT NULL,
    last_used_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_enrollment_tokens_environment_id ON enrollment_tokens(environment_id) WHERE environment_id IS NOT NULL;
ALTER TABLE environments ADD COLUMN IF NOT EXISTS enrollment_request_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS idx_environments_enrollment_request_hash ON environments(enrollment_request_hash) WHERE enrollment_request_hash IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_environments_enrollment_request_hash;
ALTER TABLE environments DROP COLUMN enrollment_request_hash;
DROP TABLE IF EXISTS enrollment_tokens;
