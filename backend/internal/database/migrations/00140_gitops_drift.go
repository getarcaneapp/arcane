package migrations

import "github.com/pressly/goose/v3"

const (
	v140Up = `
ALTER TABLE gitops_syncs ADD COLUMN managed_hashes TEXT;
ALTER TABLE gitops_syncs ADD COLUMN deployed_services TEXT;
ALTER TABLE gitops_syncs ADD COLUMN drift TEXT;`
	v140Down = `
ALTER TABLE gitops_syncs DROP COLUMN drift;
ALTER TABLE gitops_syncs DROP COLUMN deployed_services;
ALTER TABLE gitops_syncs DROP COLUMN managed_hashes;`
)

func init() {
	goose.AddMigrationContext(run(v140Up, v140Up), run(v140Down, v140Down))
}
