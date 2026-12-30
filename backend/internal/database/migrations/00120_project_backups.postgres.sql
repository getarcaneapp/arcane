-- +goose Up
CREATE TABLE IF NOT EXISTS project_backups (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    project_name text NOT NULL,
    compose_name text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'running',
    trigger text NOT NULL DEFAULT 'manual',
    destination text NOT NULL DEFAULT 'local',
    local_snapshot_id text NOT NULL DEFAULT '',
    remote_snapshot_id text NOT NULL DEFAULT '',
    s3_destination_id text NOT NULL DEFAULT '',
    size bigint NOT NULL DEFAULT 0,
    volumes text DEFAULT '[]',
    stopped_containers boolean NOT NULL DEFAULT false,
    files boolean NOT NULL DEFAULT true,
    remote_instance_id text NOT NULL DEFAULT '',
    error text NOT NULL DEFAULT '',
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone,
    completed_at timestamp with time zone
);
CREATE INDEX IF NOT EXISTS idx_project_backups_project_id ON project_backups(project_id);
UPDATE roles SET permissions = permissions || '["projects:backup"]'::jsonb
WHERE permissions @> '["volumes:backup"]'::jsonb AND permissions @> '["projects:read"]'::jsonb
    AND NOT permissions @> '["projects:backup"]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, grants.api_key_id, 'projects:backup', grants.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT DISTINCT
        source.api_key_id AS api_key_id,
        CASE WHEN COALESCE(source.environment_id, '') = '' THEN reader.environment_id ELSE source.environment_id END AS environment_id
    FROM api_key_permissions AS source
    JOIN api_key_permissions AS reader
        ON reader.api_key_id = source.api_key_id AND reader.permission = 'projects:read'
    WHERE source.permission = 'volumes:backup'
        AND (COALESCE(source.environment_id, '') = '' OR COALESCE(reader.environment_id, '') = ''
            OR reader.environment_id = source.environment_id)
) AS grants
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = grants.api_key_id
        AND existing.permission = 'projects:backup'
        AND COALESCE(existing.environment_id, '') = COALESCE(grants.environment_id, '')
);
UPDATE roles SET permissions = permissions || '["projects:restore"]'::jsonb
WHERE permissions @> '["volumes:backup"]'::jsonb AND permissions @> '["projects:read"]'::jsonb
    AND NOT permissions @> '["projects:restore"]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, grants.api_key_id, 'projects:restore', grants.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT DISTINCT
        source.api_key_id AS api_key_id,
        CASE WHEN COALESCE(source.environment_id, '') = '' THEN reader.environment_id ELSE source.environment_id END AS environment_id
    FROM api_key_permissions AS source
    JOIN api_key_permissions AS reader
        ON reader.api_key_id = source.api_key_id AND reader.permission = 'projects:read'
    WHERE source.permission = 'volumes:backup'
        AND (COALESCE(source.environment_id, '') = '' OR COALESCE(reader.environment_id, '') = ''
            OR reader.environment_id = source.environment_id)
) AS grants
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = grants.api_key_id
        AND existing.permission = 'projects:restore'
        AND COALESCE(existing.environment_id, '') = COALESCE(grants.environment_id, '')
);

-- +goose Down
UPDATE roles SET permissions = permissions - 'projects:backup' - 'projects:restore'
WHERE permissions @> '["projects:backup"]'::jsonb OR permissions @> '["projects:restore"]'::jsonb;
DELETE FROM api_key_permissions WHERE permission IN ('projects:backup', 'projects:restore');
DROP INDEX IF EXISTS idx_project_backups_project_id;
DROP TABLE IF EXISTS project_backups;
