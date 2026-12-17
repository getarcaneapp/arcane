package migrations

import "github.com/pressly/goose/v3"

const (
	v141Up   = `ALTER TABLE gitops_syncs ADD COLUMN commit_message TEXT NOT NULL DEFAULT '';`
	v141Down = `ALTER TABLE gitops_syncs DROP COLUMN commit_message;`
)

func init() {
	goose.AddMigrationContext(run(v141Up, v141Up), run(v141Down, v141Down))
}
