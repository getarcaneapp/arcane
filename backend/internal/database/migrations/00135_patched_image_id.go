package migrations

import "github.com/pressly/goose/v3"

const (
	v135Up   = `ALTER TABLE image_patches ADD COLUMN patched_image_id TEXT NOT NULL DEFAULT '';`
	v135Down = `ALTER TABLE image_patches DROP COLUMN patched_image_id;`
)

func init() {
	goose.AddMigrationContext(run(v135Up, v135Up), run(v135Down, v135Down))
}
