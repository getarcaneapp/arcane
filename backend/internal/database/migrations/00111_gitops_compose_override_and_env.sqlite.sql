-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN compose_override_path TEXT NOT NULL DEFAULT '';
ALTER TABLE gitops_syncs ADD COLUMN env_content TEXT;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN env_content;
ALTER TABLE gitops_syncs DROP COLUMN compose_override_path;
