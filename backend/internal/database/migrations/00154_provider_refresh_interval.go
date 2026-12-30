package migrations

import "github.com/pressly/goose/v3"

const (
	v154Up = `
ALTER TABLE providers ADD COLUMN refresh_interval TEXT NOT NULL DEFAULT '';
`
	v154Down = `
ALTER TABLE providers DROP COLUMN refresh_interval;
`
)

func init() {
	goose.AddMigrationContext(run(v154Up, v154Up), run(v154Down, v154Down))
}
