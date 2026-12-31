-- name: CreateHostMetricSample :exec
INSERT INTO host_metric_samples (id, created_at, updated_at, sampled_at, cpu_percent, memory_used, memory_total, disk_used, disk_total, load1, load5, load15, net_rx_rate, net_tx_rate, cpu_temperature, memory_temperature, disk_temperature)
VALUES (@id, @created_at, @updated_at, @sampled_at, @cpu_percent, @memory_used, @memory_total, @disk_used, @disk_total, @load1, @load5, @load15, @net_rx_rate, @net_tx_rate, @cpu_temperature, @memory_temperature, @disk_temperature)
ON CONFLICT DO NOTHING;

-- name: CreateContainerMetricSample :exec
INSERT INTO container_metric_samples (id, created_at, updated_at, sampled_at, container_id, container_name, project_id, cpu_percent, memory_used, memory_limit, net_rx_rate, net_tx_rate, block_read_rate, block_write_rate)
VALUES (@id, @created_at, @updated_at, @sampled_at, @container_id, @container_name, @project_id, @cpu_percent, @memory_used, @memory_limit, @net_rx_rate, @net_tx_rate, @block_read_rate, @block_write_rate)
ON CONFLICT DO NOTHING;

-- name: ListHostMetricBuckets :many
SELECT CAST(sampled_at / @bucket_seconds * @bucket_seconds AS BIGINT) AS bucket,
  AVG(cpu_percent) AS cpu_percent,
  AVG(memory_used) AS memory_used,
  AVG(memory_total) AS memory_total,
  AVG(disk_used) AS disk_used,
  AVG(disk_total) AS disk_total,
  AVG(load1) AS load1,
  AVG(load5) AS load5,
  AVG(load15) AS load15,
  CAST(AVG(net_rx_rate) AS FLOAT8) AS net_rx_rate,
  CAST(AVG(net_tx_rate) AS FLOAT8) AS net_tx_rate,
  CAST(AVG(cpu_temperature) AS FLOAT8) AS cpu_temperature,
  CAST(AVG(memory_temperature) AS FLOAT8) AS memory_temperature,
  CAST(AVG(disk_temperature) AS FLOAT8) AS disk_temperature
FROM host_metric_samples
WHERE sampled_at >= @range_start AND sampled_at <= @range_end
GROUP BY bucket
ORDER BY bucket;

-- name: ListContainerMetricBuckets :many
SELECT CAST(sampled_at / @bucket_seconds * @bucket_seconds AS BIGINT) AS bucket,
  AVG(cpu_percent) AS cpu_percent,
  AVG(memory_used) AS memory_used,
  AVG(memory_limit) AS memory_limit,
  CAST(AVG(net_rx_rate) AS FLOAT8) AS net_rx_rate,
  CAST(AVG(net_tx_rate) AS FLOAT8) AS net_tx_rate,
  CAST(AVG(block_read_rate) AS FLOAT8) AS block_read_rate,
  CAST(AVG(block_write_rate) AS FLOAT8) AS block_write_rate,
  CAST(1 AS BIGINT) AS containers
FROM container_metric_samples
WHERE container_id = @container_id AND sampled_at >= @range_start AND sampled_at <= @range_end
GROUP BY bucket
ORDER BY bucket;

-- name: ListProjectMetricBuckets :many
SELECT CAST(ticks.sampled_at / CAST(@bucket_seconds AS BIGINT) * @bucket_seconds AS BIGINT) AS bucket,
  AVG(ticks.cpu_percent) AS cpu_percent,
  AVG(ticks.memory_used) AS memory_used,
  AVG(ticks.memory_limit) AS memory_limit,
  CAST(AVG(ticks.net_rx_rate) AS FLOAT8) AS net_rx_rate,
  CAST(AVG(ticks.net_tx_rate) AS FLOAT8) AS net_tx_rate,
  CAST(AVG(ticks.block_read_rate) AS FLOAT8) AS block_read_rate,
  CAST(AVG(ticks.block_write_rate) AS FLOAT8) AS block_write_rate,
  CAST(MAX(ticks.containers) AS BIGINT) AS containers
FROM (
  SELECT sampled_at,
    SUM(cpu_percent) AS cpu_percent, SUM(memory_used) AS memory_used, SUM(CAST(memory_limit AS FLOAT8)) AS memory_limit,
    SUM(net_rx_rate) AS net_rx_rate, SUM(net_tx_rate) AS net_tx_rate,
    SUM(block_read_rate) AS block_read_rate, SUM(block_write_rate) AS block_write_rate,
    COUNT(*) AS containers
  FROM container_metric_samples
  WHERE project_id = @project_id AND sampled_at >= @range_start AND sampled_at <= @range_end
  GROUP BY sampled_at
) AS ticks
GROUP BY bucket
ORDER BY bucket;

-- name: GetOldestHostMetricSampleTime :one
SELECT sampled_at FROM host_metric_samples ORDER BY sampled_at LIMIT 1;

-- name: GetOldestContainerMetricSampleTime :one
SELECT sampled_at FROM container_metric_samples ORDER BY sampled_at LIMIT 1;

-- name: DeleteHostMetricSamplesBefore :execrows
DELETE FROM host_metric_samples WHERE sampled_at < @cutoff;

-- name: DeleteContainerMetricSamplesBefore :execrows
DELETE FROM container_metric_samples WHERE sampled_at < @cutoff;
