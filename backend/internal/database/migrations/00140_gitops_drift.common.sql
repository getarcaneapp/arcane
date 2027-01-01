-- +goose Up
ALTER TABLE gitops_syncs ADD COLUMN managed_hashes TEXT;
ALTER TABLE gitops_syncs ADD COLUMN deployed_services TEXT;
ALTER TABLE gitops_syncs ADD COLUMN drift TEXT;

-- +goose Down
ALTER TABLE gitops_syncs DROP COLUMN drift;
ALTER TABLE gitops_syncs DROP COLUMN deployed_services;
ALTER TABLE gitops_syncs DROP COLUMN managed_hashes;
