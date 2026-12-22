package migrations

import "github.com/pressly/goose/v3"

const (
	v139Up = `
ALTER TABLE webhooks ADD COLUMN targets TEXT NOT NULL DEFAULT '{}';
ALTER TABLE webhooks ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN api_key_id TEXT NOT NULL DEFAULT '';
UPDATE webhooks SET targets = '{"targetMode":"selected"}' WHERE target_type IN ('project','gitops') AND target_id <> '';`
	v139Down = `
UPDATE webhooks SET enabled = FALSE WHERE target_type IN ('project', 'gitops') AND target_id = '';
ALTER TABLE webhooks DROP COLUMN api_key_id;
ALTER TABLE webhooks DROP COLUMN user_id;
ALTER TABLE webhooks DROP COLUMN targets;`
)

func init() {
	goose.AddMigrationContext(run(v139Up, v139Up), run(v139Down, v139Down))
}
