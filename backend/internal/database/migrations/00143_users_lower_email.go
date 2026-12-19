package migrations

import "github.com/pressly/goose/v3"

const (
	v143Up   = `CREATE INDEX idx_users_lower_email ON users (LOWER(email));`
	v143Down = `DROP INDEX idx_users_lower_email;`
)

func init() {
	goose.AddMigrationContext(run(v143Up, v143Up), run(v143Down, v143Down))
}
