-- +goose Up
-- sampled_at is Unix seconds so history queries can bucket with integer division on both dialects.
CREATE TABLE IF NOT EXISTS host_metric_samples (
    id TEXT NOT NULL PRIMARY KEY,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME,
    sampled_at INTEGER NOT NULL UNIQUE,
    cpu_percent REAL NOT NULL DEFAULT 0,
    memory_used INTEGER NOT NULL DEFAULT 0,
    memory_total INTEGER NOT NULL DEFAULT 0,
    disk_used INTEGER NOT NULL DEFAULT 0,
    disk_total INTEGER NOT NULL DEFAULT 0,
    load1 REAL NOT NULL DEFAULT 0,
    load5 REAL NOT NULL DEFAULT 0,
    load15 REAL NOT NULL DEFAULT 0,
    net_rx_rate REAL,
    net_tx_rate REAL
);
CREATE TABLE IF NOT EXISTS container_metric_samples (
    id TEXT NOT NULL PRIMARY KEY,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME,
    container_id TEXT NOT NULL,
    sampled_at INTEGER NOT NULL,
    container_name TEXT NOT NULL DEFAULT '',
    project_id TEXT,
    cpu_percent REAL NOT NULL DEFAULT 0,
    memory_used INTEGER NOT NULL DEFAULT 0,
    memory_limit INTEGER NOT NULL DEFAULT 0,
    net_rx_rate REAL,
    net_tx_rate REAL,
    block_read_rate REAL,
    block_write_rate REAL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_container_metric_samples_container_time ON container_metric_samples(container_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_project_id ON container_metric_samples(project_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_sampled_at ON container_metric_samples(sampled_at);

-- +goose Down
DROP TABLE IF EXISTS container_metric_samples;
DROP TABLE IF EXISTS host_metric_samples;
