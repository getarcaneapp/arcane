package migrations

import "github.com/pressly/goose/v3"

const (
	v132Up   = `ALTER TABLE environments ADD COLUMN swarm_manager_node_id TEXT;`
	v132Down = `ALTER TABLE environments DROP COLUMN swarm_manager_node_id;`
)

func init() {
	goose.AddMigrationContext(run(v132Up, v132Up), run(v132Down, v132Down))
}
