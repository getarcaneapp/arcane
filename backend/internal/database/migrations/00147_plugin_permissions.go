package migrations

import "github.com/pressly/goose/v3"

const (
	v147Permissions = `["plugins:list","plugins:read","plugins:execute"]`
	// Migration 135 was the last change to the permission catalog.
	v147SQLitePrior = `SELECT value FROM json_each('` + v135PriorPermissions + `')
    UNION ALL SELECT value FROM json_each('` + v135ProviderPermissions + `')`
	v147PostgresPrior = `('` + v135PriorPermissions + `'::jsonb || '` + v135ProviderPermissions + `'::jsonb)`

	v147SQLiteUp = `
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM (
        SELECT value FROM json_each(roles.permissions)
        UNION SELECT value FROM json_each('` + v147Permissions + `')
    )
)
WHERE NOT EXISTS (
    ` + v147SQLitePrior + `
    EXCEPT SELECT value FROM json_each(roles.permissions)
);
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT
    lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' ||
        substr('89ab', 1 + (abs(random()) % 4), 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))),
    admins.api_key_id, granted.value, admins.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT api_key_id, MIN(environment_id) AS environment_id
    FROM api_key_permissions
    WHERE COALESCE(environment_id, '') = '' AND permission IN (` + v147SQLitePrior + `)
    GROUP BY api_key_id
    HAVING COUNT(DISTINCT permission) = (SELECT COUNT(*) FROM (` + v147SQLitePrior + `))
) AS admins
CROSS JOIN json_each('` + v147Permissions + `') AS granted
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = admins.api_key_id AND existing.permission = granted.value
        AND COALESCE(existing.environment_id, '') = ''
);
`
	v147PostgresUp = `
UPDATE roles
SET permissions = permissions || (
    SELECT COALESCE(jsonb_agg(granted), '[]'::jsonb)
    FROM jsonb_array_elements_text('` + v147Permissions + `'::jsonb) AS granted
    WHERE NOT roles.permissions @> jsonb_build_array(granted)
)
WHERE permissions @> ` + v147PostgresPrior + `;
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at)
SELECT gen_random_uuid()::text, admins.api_key_id, granted, admins.environment_id, CURRENT_TIMESTAMP
FROM (
    SELECT api_key_id, MIN(environment_id) AS environment_id
    FROM api_key_permissions
    WHERE COALESCE(environment_id, '') = ''
    GROUP BY api_key_id
    HAVING jsonb_agg(permission) @> ` + v147PostgresPrior + `
) AS admins
CROSS JOIN jsonb_array_elements_text('` + v147Permissions + `'::jsonb) AS granted
WHERE NOT EXISTS (
    SELECT 1 FROM api_key_permissions AS existing
    WHERE existing.api_key_id = admins.api_key_id AND existing.permission = granted
        AND COALESCE(existing.environment_id, '') = ''
);
`
	v147SQLiteDown = `
UPDATE roles
SET permissions = (
    SELECT json_group_array(value) FROM json_each(roles.permissions) WHERE value NOT LIKE 'plugins:%'
)
WHERE EXISTS (SELECT 1 FROM json_each(roles.permissions) WHERE value LIKE 'plugins:%');
DELETE FROM api_key_permissions WHERE permission LIKE 'plugins:%';
`
	v147PostgresDown = `
UPDATE roles
SET permissions = permissions - ARRAY['plugins:list', 'plugins:read', 'plugins:execute']
WHERE permissions ?| ARRAY['plugins:list', 'plugins:read', 'plugins:execute'];
DELETE FROM api_key_permissions WHERE permission LIKE 'plugins:%';
`
)

func init() {
	goose.AddMigrationContext(run(v147SQLiteUp, v147PostgresUp), run(v147SQLiteDown, v147PostgresDown))
}
