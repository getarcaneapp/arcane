package migrations

import "github.com/pressly/goose/v3"

const (
	v148Up   = `ALTER TABLE groups ADD COLUMN scim_external_id TEXT;`
	v148Down = `ALTER TABLE groups DROP COLUMN scim_external_id;`
)

func init() {
	goose.AddMigrationContext(run(v148Up, v148Up), run(v148Down, v148Down))
}
