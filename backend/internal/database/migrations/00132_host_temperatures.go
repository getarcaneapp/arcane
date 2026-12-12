package migrations

import (
	"github.com/pressly/goose/v3"
)

const (
	v132SQLiteUp = `
ALTER TABLE host_metric_samples ADD COLUMN cpu_temperature REAL;
ALTER TABLE host_metric_samples ADD COLUMN memory_temperature REAL;
ALTER TABLE host_metric_samples ADD COLUMN disk_temperature REAL;
`
	v132PostgresUp = `
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS cpu_temperature DOUBLE PRECISION;
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS memory_temperature DOUBLE PRECISION;
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS disk_temperature DOUBLE PRECISION;
`
	v132SQLiteDown = `
ALTER TABLE host_metric_samples DROP COLUMN disk_temperature;
ALTER TABLE host_metric_samples DROP COLUMN memory_temperature;
ALTER TABLE host_metric_samples DROP COLUMN cpu_temperature;
`
	v132PostgresDown = `
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS disk_temperature;
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS memory_temperature;
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS cpu_temperature;
`
)

func init() {
	goose.AddMigrationContext(run(v132SQLiteUp, v132PostgresUp), run(v132SQLiteDown, v132PostgresDown))
}
