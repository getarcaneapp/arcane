-- +goose Up
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM json_each(roles.permissions) WHERE value <> 'dashboard:read'
)
WHERE EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value = 'dashboard:read');
DELETE FROM api_key_permissions WHERE permission = 'dashboard:read';
