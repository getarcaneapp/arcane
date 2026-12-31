-- +goose Up
ALTER TABLE host_metric_samples ADD COLUMN cpu_temperature REAL;
ALTER TABLE host_metric_samples ADD COLUMN memory_temperature REAL;
ALTER TABLE host_metric_samples ADD COLUMN disk_temperature REAL;

-- +goose Down
ALTER TABLE host_metric_samples DROP COLUMN disk_temperature;
ALTER TABLE host_metric_samples DROP COLUMN memory_temperature;
ALTER TABLE host_metric_samples DROP COLUMN cpu_temperature;
