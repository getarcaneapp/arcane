-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN pending_redeploy BOOLEAN NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN pending_redeploy;
