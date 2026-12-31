-- +goose Up
UPDATE roles SET permissions = permissions || '["projects:jobs:run"]'::jsonb
WHERE permissions @> '["projects:deploy"]'::jsonb AND NOT permissions @> '["projects:jobs:run"]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, source.api_key_id, 'projects:jobs:run', source.environment_id, CURRENT_TIMESTAMP
FROM api_key_permissions AS source
WHERE source.permission = 'projects:deploy'
    AND NOT EXISTS (
        SELECT 1 FROM api_key_permissions AS existing
        WHERE existing.api_key_id = source.api_key_id
            AND existing.permission = 'projects:jobs:run'
            AND COALESCE(existing.environment_id, '') = COALESCE(source.environment_id, '')
    );

-- +goose Down
UPDATE roles SET permissions = permissions - 'projects:jobs:run' WHERE permissions @> '["projects:jobs:run"]'::jsonb;
DELETE FROM api_key_permissions WHERE permission = 'projects:jobs:run';
