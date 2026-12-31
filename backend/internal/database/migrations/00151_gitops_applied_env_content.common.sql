-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN applied_env_content TEXT;
UPDATE gitops_syncs SET applied_env_content = env_content WHERE mode = 'deploy' AND last_sync_status = 'success';

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN applied_env_content;
