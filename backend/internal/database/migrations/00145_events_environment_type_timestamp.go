package migrations

import "github.com/pressly/goose/v3"

const (
	v145Up   = `CREATE INDEX idx_events_environment_type_timestamp ON events (environment_id, type, timestamp DESC, id ASC);`
	v145Down = `DROP INDEX idx_events_environment_type_timestamp;`
)

func init() {
	goose.AddMigrationContext(run(v145Up, v145Up), run(v145Down, v145Down))
}
