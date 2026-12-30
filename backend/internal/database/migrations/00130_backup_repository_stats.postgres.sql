-- +goose Up
CREATE TABLE IF NOT EXISTS backup_repository_stats (
    id text PRIMARY KEY,
    snapshot_count bigint NOT NULL DEFAULT 0,
    stored_bytes bigint NOT NULL DEFAULT 0,
    raw_bytes bigint NOT NULL DEFAULT 0,
    logical_bytes bigint NOT NULL DEFAULT 0,
    created_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone
);

-- +goose Down
DROP TABLE IF EXISTS backup_repository_stats;
