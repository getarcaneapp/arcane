-- name: ListAllContainerRegistries :many
SELECT * FROM container_registries;

-- name: ListEnabledContainerRegistries :many
SELECT * FROM container_registries WHERE enabled = TRUE;

-- name: ListContainerRegistries :many
SELECT * FROM container_registries
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR url LIKE sqlc.narg('search') OR username LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'))
  AND (CAST(sqlc.narg('insecure') AS BOOLEAN) IS NULL OR insecure = sqlc.narg('insecure'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'url' THEN url WHEN 'username' THEN username WHEN 'description' THEN description WHEN 'registryType' THEN registry_type END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'updatedAt' THEN updated_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'insecure' THEN insecure WHEN 'enabled' THEN enabled END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'url' THEN url WHEN 'username' THEN username WHEN 'description' THEN description WHEN 'registryType' THEN registry_type END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'updatedAt' THEN updated_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'insecure' THEN insecure WHEN 'enabled' THEN enabled END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountContainerRegistries :one
SELECT COUNT(*) FROM container_registries
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR url LIKE sqlc.narg('search') OR username LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'))
  AND (CAST(sqlc.narg('insecure') AS BOOLEAN) IS NULL OR insecure = sqlc.narg('insecure'));

-- name: GetContainerRegistry :one
SELECT * FROM container_registries WHERE id = @id;

-- name: GetContainerRegistryForUpdate :one
SELECT * FROM container_registries WHERE id = @id FOR UPDATE;

-- name: SaveContainerRegistry :exec
INSERT INTO container_registries (id, url, username, token, description, insecure, enabled, created_at, updated_at, registry_type, aws_access_key_id, aws_secret_access_key, aws_region, ecr_token, ecr_token_generated_at, repository_names)
VALUES (@id, @url, @username, @token, @description, @insecure, @enabled, @created_at, @updated_at, @registry_type, @aws_access_key_id, @aws_secret_access_key, @aws_region, @ecr_token, @ecr_token_generated_at, @repository_names)
ON CONFLICT (id) DO UPDATE SET url = excluded.url, username = excluded.username, token = excluded.token, description = excluded.description, insecure = excluded.insecure, enabled = excluded.enabled, updated_at = excluded.updated_at, registry_type = excluded.registry_type, aws_access_key_id = excluded.aws_access_key_id, aws_secret_access_key = excluded.aws_secret_access_key, aws_region = excluded.aws_region, ecr_token = CASE WHEN container_registries.registry_type = 'ecr' AND excluded.registry_type = 'ecr' AND COALESCE(container_registries.aws_access_key_id, '') = COALESCE(excluded.aws_access_key_id, '') AND COALESCE(container_registries.aws_secret_access_key, '') = COALESCE(excluded.aws_secret_access_key, '') AND COALESCE(container_registries.aws_region, '') = COALESCE(excluded.aws_region, '') THEN COALESCE(container_registries.ecr_token, '') ELSE '' END, ecr_token_generated_at = CASE WHEN container_registries.registry_type = 'ecr' AND excluded.registry_type = 'ecr' AND COALESCE(container_registries.aws_access_key_id, '') = COALESCE(excluded.aws_access_key_id, '') AND COALESCE(container_registries.aws_secret_access_key, '') = COALESCE(excluded.aws_secret_access_key, '') AND COALESCE(container_registries.aws_region, '') = COALESCE(excluded.aws_region, '') THEN container_registries.ecr_token_generated_at END, repository_names = excluded.repository_names;

-- name: UpdateContainerRegistry :execrows
UPDATE container_registries SET url = @url, username = @username, token = @token, description = @description, insecure = @insecure, enabled = @enabled, updated_at = @updated_at, aws_access_key_id = @aws_access_key_id, aws_secret_access_key = @aws_secret_access_key, aws_region = @aws_region, ecr_token = CASE WHEN CAST(@clear_ecr_token AS BOOLEAN) THEN '' ELSE COALESCE(ecr_token, '') END, ecr_token_generated_at = CASE WHEN CAST(@clear_ecr_token AS BOOLEAN) THEN NULL ELSE ecr_token_generated_at END, repository_names = @repository_names
WHERE id = @id AND registry_type = @registry_type AND url = @previous_url AND username = @previous_username AND token = @previous_token AND COALESCE(description, '') = COALESCE(@previous_description, '') AND insecure = @previous_insecure AND enabled = @previous_enabled AND CAST(repository_names AS TEXT) = CAST(@previous_repository_names AS TEXT) AND COALESCE(aws_access_key_id, '') = COALESCE(@previous_aws_access_key_id, '') AND COALESCE(aws_secret_access_key, '') = COALESCE(@previous_aws_secret_access_key, '') AND COALESCE(aws_region, '') = COALESCE(@previous_aws_region, '');

-- name: SetContainerRegistryECRToken :exec
UPDATE container_registries SET ecr_token = @ecr_token, ecr_token_generated_at = @ecr_token_generated_at, updated_at = @updated_at
WHERE id = @id AND registry_type = 'ecr' AND url = @url AND COALESCE(aws_region, '') = COALESCE(@aws_region, '') AND COALESCE(aws_access_key_id, '') = COALESCE(@aws_access_key_id, '') AND COALESCE(aws_secret_access_key, '') = COALESCE(@aws_secret_access_key, '');

-- name: DeleteContainerRegistry :execrows
DELETE FROM container_registries WHERE id = @id;
