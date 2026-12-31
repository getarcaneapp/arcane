-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN redeploy_policy TEXT NOT NULL DEFAULT 'running';
UPDATE gitops_syncs SET redeploy_policy = 'always' WHERE redeploy_after_sync = 1;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN redeploy_policy;
