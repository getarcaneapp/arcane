-- name: ListRoles :many
SELECT * FROM roles
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'builtIn' THEN built_in END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'builtIn' THEN built_in END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: ListRolesByAssignedUsers :many
SELECT * FROM roles
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
ORDER BY (
  SELECT CASE WHEN CAST(@descending AS BOOLEAN) THEN -COUNT(*) ELSE COUNT(*) END FROM (
    SELECT user_role_assignments.user_id FROM user_role_assignments WHERE user_role_assignments.role_id = roles.id
    UNION
    SELECT group_members.user_id FROM group_role_assignments
    JOIN group_members ON group_members.group_id = group_role_assignments.group_id
    WHERE group_role_assignments.role_id = roles.id
  ) AS assigned_users
), id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountRoles :one
SELECT COUNT(*) FROM roles
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'));

-- name: ListAllRoles :many
SELECT * FROM roles ORDER BY name;

-- name: ListRolesByIDOrName :many
SELECT * FROM roles
WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids'))) OR name IN (SELECT key FROM json_each(sqlc.narg('names')));

-- name: GetRole :one
SELECT * FROM roles WHERE id = @id;

-- name: GetRoleForUpdate :one
SELECT * FROM roles WHERE id = @id FOR UPDATE;

-- name: SaveRole :exec
INSERT INTO roles (id, name, description, permissions, built_in, created_at, updated_at)
VALUES (@id, @name, @description, @permissions, @built_in, @created_at, @updated_at)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, description = excluded.description, permissions = excluded.permissions, built_in = excluded.built_in, updated_at = excluded.updated_at;

-- name: DeleteRole :exec
DELETE FROM roles WHERE id = @id;

-- name: RoleHasFederatedCredentials :one
SELECT EXISTS (SELECT 1 FROM federated_credentials WHERE role_id = @role_id);

-- name: CountRoleUsers :many
SELECT role_id, COUNT(*) AS count FROM (
  SELECT role_id, user_id FROM user_role_assignments WHERE role_id IN (SELECT key FROM json_each(sqlc.narg('role_ids')))
  UNION
  SELECT group_role_assignments.role_id, group_members.user_id FROM group_role_assignments
  JOIN group_members ON group_members.group_id = group_role_assignments.group_id
  WHERE group_role_assignments.role_id IN (SELECT key FROM json_each(sqlc.narg('role_ids')))
) AS assigned_users
GROUP BY role_id;

-- name: ListRoleUsersForUpdate :many
SELECT id FROM users
WHERE id IN (
  SELECT user_role_assignments.user_id FROM user_role_assignments WHERE user_role_assignments.role_id = @role_id
  UNION
  SELECT group_members.user_id FROM group_role_assignments
  JOIN group_members ON group_members.group_id = group_role_assignments.group_id
  WHERE group_role_assignments.role_id = @role_id
)
ORDER BY id
FOR UPDATE;

-- name: LockGlobalAdmins :exec
SELECT pg_advisory_xact_lock(@key);

-- name: ListRolePermissions :many
SELECT id, permissions FROM roles WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListGlobalGrants :many
SELECT assignments.user_id, assignments.role_id
FROM (
  SELECT user_id, role_id FROM user_role_assignments
  WHERE environment_id IS NULL AND (CAST(sqlc.narg('excluded_source') AS TEXT) IS NULL OR source <> sqlc.narg('excluded_source'))
  UNION ALL
  SELECT group_members.user_id, group_role_assignments.role_id FROM group_members
  JOIN group_role_assignments ON group_role_assignments.group_id = group_members.group_id
  WHERE group_role_assignments.environment_id IS NULL AND (CAST(sqlc.narg('excluded_source') AS TEXT) IS NULL OR group_members.source <> sqlc.narg('excluded_source'))
) AS assignments
JOIN users ON users.id = assignments.user_id
WHERE users.is_service_account = @is_service_account AND users.disabled = @disabled AND users.id <> @excluded_user_id;

-- name: ListUserGrants :many
SELECT user_id, role_id, environment_id, resource_type, resource_id FROM user_role_assignments
WHERE user_id IN (SELECT key FROM json_each(sqlc.narg('user_ids')))
UNION ALL
SELECT group_members.user_id, group_role_assignments.role_id, group_role_assignments.environment_id, group_role_assignments.resource_type, group_role_assignments.resource_id
FROM group_members JOIN group_role_assignments ON group_role_assignments.group_id = group_members.group_id
WHERE group_members.user_id IN (SELECT key FROM json_each(sqlc.narg('user_ids')));

-- name: ListUserAssignments :many
SELECT sqlc.embed(user_role_assignments), roles.name AS role_name
FROM user_role_assignments JOIN roles ON roles.id = user_role_assignments.role_id
WHERE user_role_assignments.user_id IN (SELECT key FROM json_each(sqlc.narg('user_ids')))
ORDER BY user_role_assignments.source, user_role_assignments.role_id;

-- name: CreateUserAssignment :exec
INSERT INTO user_role_assignments (id, user_id, role_id, environment_id, source, created_at, updated_at, resource_type, resource_id)
VALUES (@id, @user_id, @role_id, @environment_id, @source, @created_at, @updated_at, @resource_type, @resource_id);

-- name: DeleteUserAssignments :exec
DELETE FROM user_role_assignments WHERE user_id = @user_id AND source = @source;

-- name: ListUnassignedUserLegacyRoles :many
SELECT id, CAST(roles AS TEXT) AS roles FROM users
WHERE NOT EXISTS (SELECT 1 FROM user_role_assignments WHERE user_role_assignments.user_id = users.id);

-- name: GetUserIDForUpdate :one
SELECT id FROM users WHERE id = @id FOR UPDATE;

-- name: GetActiveUserID :one
SELECT id FROM users WHERE id = @id AND disabled = @disabled;

-- name: GetApiKeyAccess :one
SELECT user_id, environment_id, expires_at, kind FROM api_keys WHERE id = @id;

-- name: ListApiKeyPermissions :many
SELECT * FROM api_key_permissions WHERE api_key_id = @api_key_id;

-- name: CreateApiKeyPermission :exec
INSERT INTO api_key_permissions (id, api_key_id, permission, environment_id, created_at, updated_at)
VALUES (@id, @api_key_id, @permission, @environment_id, @created_at, @updated_at);

-- name: DeleteApiKeyPermissions :exec
DELETE FROM api_key_permissions WHERE api_key_id = @api_key_id;

-- name: ListOidcRoleMappings :many
SELECT * FROM oidc_role_mappings ORDER BY claim_value, role_id;

-- name: GetOidcRoleMappingForUpdate :one
SELECT * FROM oidc_role_mappings WHERE id = @id FOR UPDATE;

-- name: CreateOidcRoleMapping :exec
INSERT INTO oidc_role_mappings (id, claim_value, role_id, environment_id, source, created_at, updated_at)
VALUES (@id, @claim_value, @role_id, @environment_id, @source, @created_at, @updated_at);

-- name: UpdateOidcRoleMapping :exec
UPDATE oidc_role_mappings SET claim_value = @claim_value, role_id = @role_id, environment_id = @environment_id, updated_at = @updated_at WHERE id = @id;

-- name: DeleteOidcRoleMapping :exec
DELETE FROM oidc_role_mappings WHERE id = @id;

-- name: DeleteOidcRoleMappingsBySource :exec
DELETE FROM oidc_role_mappings WHERE source = @source;

-- name: FindRoleIDs :many
SELECT id FROM roles WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: FindEnvironmentIDs :many
SELECT id FROM environments WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: FindUserIDs :many
SELECT id FROM users WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));
