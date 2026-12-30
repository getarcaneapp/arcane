-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN IF NOT EXISTS pending_redeploy BOOLEAN NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN IF EXISTS pending_redeploy;
