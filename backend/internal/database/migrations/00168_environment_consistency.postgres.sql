-- +goose Up
UPDATE environments SET name = '' WHERE name IS NULL;
ALTER TABLE environments ALTER COLUMN name SET DEFAULT '', ALTER COLUMN name SET NOT NULL;

UPDATE environments SET api_url = api_url || '-' || gen_random_uuid()
WHERE id IN (
    SELECT id FROM (
        SELECT id, ROW_NUMBER() OVER (PARTITION BY LOWER(api_url) ORDER BY hidden, created_at, id) AS position
        FROM environments WHERE id <> '0'
    ) AS ranked WHERE position > 1
);
DROP INDEX idx_environments_enabled;
CREATE UNIQUE INDEX idx_environments_agent_url ON environments(LOWER(api_url)) WHERE id <> '0';

UPDATE environments SET enabled = (enabled AND NOT hidden), parent_environment_id = NULL, swarm_node_id = NULL, swarm_manager_node_id = NULL
WHERE parent_environment_id <> '0' AND parent_environment_id NOT IN (SELECT id FROM environments);
UPDATE environments SET parent_environment_id = NULL, swarm_node_id = NULL, swarm_manager_node_id = NULL
WHERE id IN (
    SELECT id FROM (
        SELECT id, ROW_NUMBER() OVER (PARTITION BY parent_environment_id, swarm_node_id ORDER BY last_seen DESC NULLS LAST, created_at, id) AS position
        FROM environments WHERE hidden = FALSE AND parent_environment_id IS NOT NULL AND swarm_node_id IS NOT NULL
    ) AS ranked WHERE position > 1
);
DROP INDEX idx_environments_parent_environment_id;
CREATE UNIQUE INDEX idx_environments_visible_swarm_node ON environments(parent_environment_id, swarm_node_id) WHERE hidden = FALSE AND swarm_node_id IS NOT NULL;

DELETE FROM enrollment_tokens WHERE environment_id IS NOT NULL AND environment_id NOT IN (SELECT id FROM environments);
ALTER TABLE enrollment_tokens ADD CONSTRAINT enrollment_tokens_environment_id_fkey FOREIGN KEY (environment_id) REFERENCES environments(id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE enrollment_tokens DROP CONSTRAINT enrollment_tokens_environment_id_fkey;
DROP INDEX idx_environments_visible_swarm_node;
CREATE INDEX idx_environments_parent_environment_id ON environments(parent_environment_id);
DROP INDEX idx_environments_agent_url;
CREATE INDEX idx_environments_enabled ON environments(enabled);
ALTER TABLE environments ALTER COLUMN name DROP NOT NULL, ALTER COLUMN name DROP DEFAULT;
