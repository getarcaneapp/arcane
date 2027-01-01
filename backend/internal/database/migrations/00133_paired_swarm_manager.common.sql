-- +goose Up
ALTER TABLE environments ADD COLUMN paired_swarm_manager_id TEXT;

-- +goose Down
ALTER TABLE environments DROP COLUMN paired_swarm_manager_id;
