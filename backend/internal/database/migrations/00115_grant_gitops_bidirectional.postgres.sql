-- +goose Up
UPDATE roles SET permissions = permissions || '["gitops:bidirectional"]'::jsonb
WHERE permissions @> '["gitops:backup"]'::jsonb AND NOT permissions @> '["gitops:bidirectional"]'::jsonb;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, source.api_key_id, 'gitops:bidirectional', source.environment_id, CURRENT_TIMESTAMP
FROM api_key_permissions AS source
WHERE source.permission = 'gitops:backup'
    AND NOT EXISTS (
        SELECT 1 FROM api_key_permissions AS existing
        WHERE existing.api_key_id = source.api_key_id
            AND existing.permission = 'gitops:bidirectional'
            AND COALESCE(existing.environment_id, '') = COALESCE(source.environment_id, '')
    );

-- +goose Down
UPDATE roles SET permissions = permissions - 'gitops:bidirectional' WHERE permissions @> '["gitops:bidirectional"]'::jsonb;
DELETE FROM api_key_permissions WHERE permission = 'gitops:bidirectional';
