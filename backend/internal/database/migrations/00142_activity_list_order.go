package migrations

import "github.com/pressly/goose/v3"

const (
	v142Up = `CREATE INDEX idx_activities_environment_list_order ON activities (
		environment_id,
		(CASE WHEN status IN ('queued', 'running') THEN 0 ELSE 1 END) ASC,
		(COALESCE(ended_at, created_at)) DESC,
		id DESC
	);`
	v142Down = `DROP INDEX idx_activities_environment_list_order;`
)

func init() {
	goose.AddMigrationContext(run(v142Up, v142Up), run(v142Down, v142Down))
}
