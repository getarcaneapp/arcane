package migrations

import "github.com/pressly/goose/v3"

const (
	v136Up   = `ALTER TABLE image_patches ADD COLUMN patched_image_id TEXT NOT NULL DEFAULT '';`
	v136Down = `ALTER TABLE image_patches DROP COLUMN patched_image_id;`
)

func init() {
	goose.AddMigrationContext(run(v136Up, v136Up), run(v136Down, v136Down))
}
