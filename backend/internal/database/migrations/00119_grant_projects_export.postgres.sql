-- +goose Up
UPDATE roles SET permissions = permissions || '["projects:export"]'::jsonb
WHERE permissions @> '["projects:create"]'::jsonb AND NOT permissions @> '["projects:export"]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, source.api_key_id, 'projects:export', source.environment_id, CURRENT_TIMESTAMP
FROM api_key_permissions AS source
WHERE source.permission = 'projects:create'
    AND NOT EXISTS (
        SELECT 1 FROM api_key_permissions AS existing
        WHERE existing.api_key_id = source.api_key_id
            AND existing.permission = 'projects:export'
            AND COALESCE(existing.environment_id, '') = COALESCE(source.environment_id, '')
    );

-- +goose Down
UPDATE roles SET permissions = permissions - 'projects:export' WHERE permissions @> '["projects:export"]'::jsonb;
DELETE FROM api_key_permissions WHERE permission = 'projects:export';
