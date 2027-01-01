-- +goose Up
-- sampled_at is Unix seconds so history queries can bucket with integer division on both dialects.
CREATE TABLE IF NOT EXISTS host_metric_samples (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ,
    sampled_at BIGINT NOT NULL UNIQUE,
    cpu_percent DOUBLE PRECISION NOT NULL DEFAULT 0,
    memory_used BIGINT NOT NULL DEFAULT 0,
    memory_total BIGINT NOT NULL DEFAULT 0,
    disk_used BIGINT NOT NULL DEFAULT 0,
    disk_total BIGINT NOT NULL DEFAULT 0,
    load1 DOUBLE PRECISION NOT NULL DEFAULT 0,
    load5 DOUBLE PRECISION NOT NULL DEFAULT 0,
    load15 DOUBLE PRECISION NOT NULL DEFAULT 0,
    net_rx_rate DOUBLE PRECISION,
    net_tx_rate DOUBLE PRECISION
);
CREATE TABLE IF NOT EXISTS container_metric_samples (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ,
    container_id TEXT NOT NULL,
    sampled_at BIGINT NOT NULL,
    container_name TEXT NOT NULL DEFAULT '',
    project_id TEXT,
    cpu_percent DOUBLE PRECISION NOT NULL DEFAULT 0,
    memory_used BIGINT NOT NULL DEFAULT 0,
    memory_limit BIGINT NOT NULL DEFAULT 0,
    net_rx_rate DOUBLE PRECISION,
    net_tx_rate DOUBLE PRECISION,
    block_read_rate DOUBLE PRECISION,
    block_write_rate DOUBLE PRECISION
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_container_metric_samples_container_time ON container_metric_samples(container_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_project_id ON container_metric_samples(project_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_sampled_at ON container_metric_samples(sampled_at);

-- +goose Down
DROP TABLE IF EXISTS container_metric_samples;
DROP TABLE IF EXISTS host_metric_samples;
