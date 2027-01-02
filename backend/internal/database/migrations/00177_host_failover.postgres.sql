-- +goose Up
ALTER TABLE environments ADD COLUMN failover BOOLEAN NOT NULL DEFAULT FALSE;
CREATE TABLE failover_workloads (
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    resource_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL,
    reason TEXT NOT NULL,
    detail TEXT NOT NULL,
    definition TEXT NOT NULL,
    backup_at TIMESTAMP WITH TIME ZONE,
    target_environment_id TEXT NOT NULL,
    PRIMARY KEY (environment_id, resource_id)
);

-- +goose Down
DROP TABLE failover_workloads;
ALTER TABLE environments DROP COLUMN failover;
