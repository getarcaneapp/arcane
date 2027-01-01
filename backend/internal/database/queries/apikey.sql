-- name: ListApiKeys :many
SELECT * FROM api_keys
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('expires_before') AS TIMESTAMPTZ) IS NULL OR expires_at <= sqlc.narg('expires_before'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'expiresAt' THEN expires_at WHEN 'lastUsedAt' THEN last_used_at WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'expiresAt' THEN expires_at WHEN 'lastUsedAt' THEN last_used_at WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountApiKeys :one
SELECT COUNT(*) FROM api_keys
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('expires_before') AS TIMESTAMPTZ) IS NULL OR expires_at <= sqlc.narg('expires_before'));

-- name: ListUserApiKeys :many
SELECT * FROM api_keys WHERE user_id = @user_id ORDER BY created_at DESC;

-- name: ListApiKeysByPrefix :many
SELECT * FROM api_keys WHERE key_prefix = @key_prefix;

-- name: GetApiKey :one
SELECT * FROM api_keys WHERE id = @id;

-- name: GetApiKeyForUpdate :one
SELECT * FROM api_keys WHERE id = @id FOR UPDATE;

-- name: GetManagedApiKey :one
SELECT * FROM api_keys WHERE managed_by = @managed_by ORDER BY created_at DESC LIMIT 1;

-- name: ListManagedApiKeysForUpdate :many
SELECT * FROM api_keys WHERE id IN (SELECT managed.id FROM api_keys AS managed WHERE managed.managed_by = @managed_by) ORDER BY created_at, id FOR UPDATE;

-- name: LockManagedApiKeys :exec
SELECT pg_advisory_xact_lock(hashtext('api_keys.managed_by'), hashtext(@managed_by));

-- name: ListBootstrapApiKeysWithoutPermissions :many
SELECT id, user_id, environment_id FROM api_keys
WHERE (user_id IS NULL OR managed_by IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM api_key_permissions WHERE api_key_permissions.api_key_id = api_keys.id)
FOR UPDATE;

-- name: SaveApiKey :exec
INSERT INTO api_keys (id, name, description, key_hash, key_prefix, user_id, expires_at, last_used_at, created_at, updated_at, environment_id, managed_by, kind)
VALUES (@id, @name, @description, @key_hash, @key_prefix, @user_id, @expires_at, @last_used_at, @created_at, @updated_at, @environment_id, @managed_by, @kind)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, description = excluded.description, expires_at = excluded.expires_at, updated_at = excluded.updated_at;

-- name: MarkApiKeyUsed :exec
UPDATE api_keys SET last_used_at = @now, updated_at = @updated_at
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < @used_before);

-- name: UpgradeApiKeyHash :exec
UPDATE api_keys SET key_hash = @key_hash WHERE id = @id AND key_hash = @previous_key_hash;

-- name: DeleteUnlinkedApiKey :execrows
DELETE FROM api_keys WHERE api_keys.id = @id AND NOT EXISTS (SELECT 1 FROM environments WHERE environments.api_key_id = api_keys.id);

-- name: DeleteApiKeys :exec
DELETE FROM api_keys WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: IsEnvironmentApiKey :one
SELECT EXISTS (SELECT 1 FROM environments WHERE api_key_id = @api_key_id);

-- name: ListEnvironmentApiKeyIDs :many
SELECT api_key_id FROM environments WHERE api_key_id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListApiKeyGrants :many
SELECT api_key_id, permission, environment_id FROM api_key_permissions WHERE api_key_id IN (SELECT key FROM json_each(sqlc.narg('api_key_ids')));
