package migrations

import (
	"github.com/pressly/goose/v3"
)

const (
	// sampled_at is Unix seconds so history queries can bucket with integer division on both dialects.
	v130SQLiteUp = `
CREATE TABLE IF NOT EXISTS host_metric_samples (
    sampled_at INTEGER PRIMARY KEY,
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
    block_write_rate REAL,
    PRIMARY KEY (container_id, sampled_at)
);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_project_id ON container_metric_samples(project_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_sampled_at ON container_metric_samples(sampled_at);
`
	v130PostgresUp = `
CREATE TABLE IF NOT EXISTS host_metric_samples (
    sampled_at BIGINT PRIMARY KEY,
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
    block_write_rate DOUBLE PRECISION,
    PRIMARY KEY (container_id, sampled_at)
);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_project_id ON container_metric_samples(project_id, sampled_at);
CREATE INDEX IF NOT EXISTS idx_container_metric_samples_sampled_at ON container_metric_samples(sampled_at);
`
	v130Down = `
DROP TABLE IF EXISTS container_metric_samples;
DROP TABLE IF EXISTS host_metric_samples;
`
)

func init() {
	goose.AddMigrationContext(run(v130SQLiteUp, v130PostgresUp), run(v130Down, v130Down))
}
