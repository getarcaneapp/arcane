package migrations

import "github.com/pressly/goose/v3"

const (
	v147Up = `
ALTER TABLE users ADD COLUMN scim_external_id TEXT;
ALTER TABLE users ADD COLUMN scim_email_type TEXT;
ALTER TABLE users ADD COLUMN scim_given_name TEXT;
ALTER TABLE users ADD COLUMN scim_family_name TEXT;
CREATE INDEX idx_users_scim_external_id ON users(scim_external_id);
`
	v147Down = `
DROP INDEX idx_users_scim_external_id;
ALTER TABLE users DROP COLUMN scim_family_name;
ALTER TABLE users DROP COLUMN scim_given_name;
ALTER TABLE users DROP COLUMN scim_email_type;
ALTER TABLE users DROP COLUMN scim_external_id;
`
)

func init() {
	goose.AddMigrationContext(run(v147Up, v147Up), run(v147Down, v147Down))
}
