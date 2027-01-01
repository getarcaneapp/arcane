-- +goose Up
CREATE TABLE IF NOT EXISTS backup_repository_stats (
    id TEXT PRIMARY KEY,
    snapshot_count INTEGER NOT NULL DEFAULT 0,
    stored_bytes INTEGER NOT NULL DEFAULT 0,
    raw_bytes INTEGER NOT NULL DEFAULT 0,
    logical_bytes INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME
);

-- +goose Down
DROP TABLE IF EXISTS backup_repository_stats;
