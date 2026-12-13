package migrations

import "github.com/pressly/goose/v3"

const (
	v133Up   = `ALTER TABLE environments ADD COLUMN paired_swarm_manager_id TEXT;`
	v133Down = `ALTER TABLE environments DROP COLUMN paired_swarm_manager_id;`
)

func init() {
	goose.AddMigrationContext(run(v133Up, v133Up), run(v133Down, v133Down))
}
