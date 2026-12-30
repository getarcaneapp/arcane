package migrations

import "github.com/pressly/goose/v3"

const (
	v156Up = `
ALTER TABLE gitops_syncs ADD COLUMN parent_sync_id TEXT REFERENCES gitops_syncs(id) ON DELETE SET NULL;
ALTER TABLE gitops_syncs ADD COLUMN discover_path TEXT NOT NULL DEFAULT '';
ALTER TABLE gitops_syncs ADD COLUMN discover_include TEXT;
ALTER TABLE gitops_syncs ADD COLUMN discover_exclude TEXT;
ALTER TABLE gitops_syncs ADD COLUMN discover_prune BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX idx_gitops_syncs_parent_sync_id ON gitops_syncs(parent_sync_id);
`
	v156Down = `
DROP INDEX IF EXISTS idx_gitops_syncs_parent_sync_id;
ALTER TABLE gitops_syncs DROP COLUMN discover_prune;
ALTER TABLE gitops_syncs DROP COLUMN discover_exclude;
ALTER TABLE gitops_syncs DROP COLUMN discover_include;
ALTER TABLE gitops_syncs DROP COLUMN discover_path;
ALTER TABLE gitops_syncs DROP COLUMN parent_sync_id;
`
)

func init() {
	goose.AddMigrationContext(run(v156Up, v156Up), run(v156Down, v156Down))
}
