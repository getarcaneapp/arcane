-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN commit_message TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN commit_message;
