package migrations

import "github.com/pressly/goose/v3"

const (
	v144Up   = `CREATE INDEX idx_events_environment_severity ON events (environment_id, severity);`
	v144Down = `DROP INDEX idx_events_environment_severity;`
)

func init() {
	goose.AddMigrationContext(run(v144Up, v144Up), run(v144Down, v144Down))
}
