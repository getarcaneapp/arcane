-- +goose Up
CREATE TABLE git_credentials (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ,
    name TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    auth_type TEXT NOT NULL,
    secret TEXT NOT NULL,
    managed BOOLEAN NOT NULL DEFAULT FALSE
);
ALTER TABLE git_repositories ADD COLUMN credential_id TEXT REFERENCES git_credentials(id) ON DELETE RESTRICT;
CREATE INDEX idx_git_repositories_credential_id ON git_repositories(credential_id);

-- +goose Down
DROP INDEX idx_git_repositories_credential_id;
ALTER TABLE git_repositories DROP COLUMN credential_id;
DROP TABLE git_credentials;
