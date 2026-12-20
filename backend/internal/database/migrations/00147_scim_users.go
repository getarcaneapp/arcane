package migrations

import "github.com/pressly/goose/v3"

const (
	v147SQLiteUp = `
ALTER TABLE users ADD COLUMN scim_external_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_scim_external_id ON users(scim_external_id);
`
	v147SQLiteDown = `
DROP INDEX IF EXISTS idx_users_scim_external_id;
ALTER TABLE users DROP COLUMN scim_external_id;
`
	v147PostgresUp = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS scim_external_id text;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_scim_external_id ON users(scim_external_id);
`
	v147PostgresDown = `
DROP INDEX IF EXISTS idx_users_scim_external_id;
ALTER TABLE users DROP COLUMN IF EXISTS scim_external_id;
`
)

func init() {
	goose.AddMigrationContext(run(v147SQLiteUp, v147PostgresUp), run(v147SQLiteDown, v147PostgresDown))
}
