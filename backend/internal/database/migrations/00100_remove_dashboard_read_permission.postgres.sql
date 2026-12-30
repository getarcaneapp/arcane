-- +goose Up
UPDATE roles SET permissions = permissions - 'dashboard:read' WHERE permissions @> '["dashboard:read"]'::jsonb;
DELETE FROM api_key_permissions WHERE permission = 'dashboard:read';
