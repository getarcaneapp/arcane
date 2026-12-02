package migrations

import (
	"github.com/pressly/goose/v3"
)

const (
	v129SQLiteUp = `
ALTER TABLE gitops_syncs ADD COLUMN redeploy_policy TEXT NOT NULL DEFAULT 'running';
UPDATE gitops_syncs SET redeploy_policy = 'always' WHERE redeploy_after_sync = 1;
`
	v129SQLiteDown = `
ALTER TABLE gitops_syncs DROP COLUMN redeploy_policy;
`
	v129PostgresUp = `
ALTER TABLE gitops_syncs ADD COLUMN IF NOT EXISTS redeploy_policy text NOT NULL DEFAULT 'running';
UPDATE gitops_syncs SET redeploy_policy = 'always' WHERE redeploy_after_sync = true;
`
	v129PostgresDown = `
ALTER TABLE gitops_syncs DROP COLUMN IF EXISTS redeploy_policy;
`
)

func init() {
	goose.AddMigrationContext(run(v129SQLiteUp, v129PostgresUp), run(v129SQLiteDown, v129PostgresDown))
}
