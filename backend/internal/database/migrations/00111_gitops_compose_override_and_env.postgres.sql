-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN IF NOT EXISTS compose_override_path text NOT NULL DEFAULT '';
ALTER TABLE gitops_syncs ADD COLUMN IF NOT EXISTS env_content text;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN IF EXISTS env_content;
ALTER TABLE gitops_syncs DROP COLUMN IF EXISTS compose_override_path;
