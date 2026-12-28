package migrations

import "github.com/pressly/goose/v3"

const (
	v153Up = `
ALTER TABLE s3_destinations ADD COLUMN type TEXT NOT NULL DEFAULT 's3';
ALTER TABLE s3_destinations ADD COLUMN host_key TEXT NOT NULL DEFAULT '';
`
	v153Down = `
DELETE FROM s3_destinations WHERE type <> 's3';
ALTER TABLE s3_destinations DROP COLUMN host_key;
ALTER TABLE s3_destinations DROP COLUMN type;
`
)

func init() {
	goose.AddMigrationContext(run(v153Up, v153Up), run(v153Down, v153Down))
}
