-- +goose Up
ALTER TABLE git_repositories ADD COLUMN provider TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE git_repositories DROP COLUMN provider;
