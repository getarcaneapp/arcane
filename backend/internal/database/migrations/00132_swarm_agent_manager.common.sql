-- +goose Up
ALTER TABLE environments ADD COLUMN swarm_manager_node_id TEXT;

-- +goose Down
ALTER TABLE environments DROP COLUMN swarm_manager_node_id;
