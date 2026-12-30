-- +goose Up
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS cpu_temperature DOUBLE PRECISION;
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS memory_temperature DOUBLE PRECISION;
ALTER TABLE host_metric_samples ADD COLUMN IF NOT EXISTS disk_temperature DOUBLE PRECISION;

-- +goose Down
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS disk_temperature;
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS memory_temperature;
ALTER TABLE host_metric_samples DROP COLUMN IF EXISTS cpu_temperature;
