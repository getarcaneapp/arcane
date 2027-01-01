-- +goose Up
UPDATE environments SET last_seen = strftime('%Y-%m-%d %H:%M:%S', substr(last_seen, 1, 19) || substr(last_seen, -6)) || substr(last_seen, 20, length(last_seen) - 25) || '+00:00'
WHERE last_seen GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND last_seen NOT LIKE '%+00:00' AND datetime(last_seen) IS NOT NULL;
UPDATE environments SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE environments SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE enrollment_tokens SET last_used_at = strftime('%Y-%m-%d %H:%M:%S', substr(last_used_at, 1, 19) || substr(last_used_at, -6)) || substr(last_used_at, 20, length(last_used_at) - 25) || '+00:00'
WHERE last_used_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND last_used_at NOT LIKE '%+00:00' AND datetime(last_used_at) IS NOT NULL;
UPDATE enrollment_tokens SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE enrollment_tokens SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;

UPDATE environments SET name = '' WHERE name IS NULL;

UPDATE environments SET api_url = api_url || '-' || lower(hex(randomblob(16)))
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
CREATE TABLE enrollment_tokens_new (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    token_encrypted TEXT NOT NULL,
    environment_id  TEXT REFERENCES environments(id) ON DELETE CASCADE,
    max_uses        INTEGER,
    use_count       INTEGER NOT NULL DEFAULT 0,
    last_used_at    DATETIME,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME
);
INSERT INTO enrollment_tokens_new (id, name, token_hash, token_encrypted, environment_id, max_uses, use_count, last_used_at, created_at, updated_at)
SELECT id, name, token_hash, token_encrypted, environment_id, max_uses, use_count, last_used_at, created_at, updated_at FROM enrollment_tokens;
DROP TABLE enrollment_tokens;
ALTER TABLE enrollment_tokens_new RENAME TO enrollment_tokens;
CREATE UNIQUE INDEX idx_enrollment_tokens_environment_id ON enrollment_tokens(environment_id) WHERE environment_id IS NOT NULL;

-- +goose Down
CREATE TABLE enrollment_tokens_new (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    token_encrypted TEXT NOT NULL,
    environment_id  TEXT,
    max_uses        INTEGER,
    use_count       INTEGER NOT NULL DEFAULT 0,
    last_used_at    DATETIME,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME
);
INSERT INTO enrollment_tokens_new (id, name, token_hash, token_encrypted, environment_id, max_uses, use_count, last_used_at, created_at, updated_at)
SELECT id, name, token_hash, token_encrypted, environment_id, max_uses, use_count, last_used_at, created_at, updated_at FROM enrollment_tokens;
DROP TABLE enrollment_tokens;
ALTER TABLE enrollment_tokens_new RENAME TO enrollment_tokens;
CREATE UNIQUE INDEX idx_enrollment_tokens_environment_id ON enrollment_tokens(environment_id) WHERE environment_id IS NOT NULL;
DROP INDEX idx_environments_visible_swarm_node;
CREATE INDEX idx_environments_parent_environment_id ON environments(parent_environment_id);
DROP INDEX idx_environments_agent_url;
CREATE INDEX idx_environments_enabled ON environments(enabled);
