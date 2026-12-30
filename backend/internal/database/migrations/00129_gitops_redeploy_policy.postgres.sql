-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN IF NOT EXISTS redeploy_policy text NOT NULL DEFAULT 'running';
UPDATE gitops_syncs SET redeploy_policy = 'always' WHERE redeploy_after_sync = true;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN IF EXISTS redeploy_policy;
