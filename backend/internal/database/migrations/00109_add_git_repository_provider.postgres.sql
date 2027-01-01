-- +goose Up
ALTER TABLE git_repositories ADD COLUMN IF NOT EXISTS provider text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE git_repositories DROP COLUMN IF EXISTS provider;
