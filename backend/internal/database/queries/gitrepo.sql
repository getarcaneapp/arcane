-- name: ListAllGitRepositories :many
SELECT * FROM git_repositories;

-- name: ListGitRepositories :many
SELECT * FROM git_repositories
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR url LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'))
  AND (CAST(sqlc.narg('auth_types') AS JSON) IS NULL OR auth_type IN (SELECT key FROM json_each(sqlc.narg('auth_types'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name WHEN 'url' THEN url WHEN 'provider' THEN provider WHEN 'authType' THEN auth_type WHEN 'username' THEN username WHEN 'description' THEN description END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'enabled' THEN enabled END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name WHEN 'url' THEN url WHEN 'provider' THEN provider WHEN 'authType' THEN auth_type WHEN 'username' THEN username WHEN 'description' THEN description END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'enabled' THEN enabled END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountGitRepositories :one
SELECT COUNT(*) FROM git_repositories
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR url LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'))
  AND (CAST(sqlc.narg('auth_types') AS JSON) IS NULL OR auth_type IN (SELECT key FROM json_each(sqlc.narg('auth_types'))));

-- name: ListGitRepositoriesByID :many
SELECT * FROM git_repositories WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListEnabledGitRepositoriesByURL :many
SELECT * FROM git_repositories
WHERE enabled = TRUE AND (url = @url OR url LIKE @url_pattern);

-- name: GetGitRepository :one
SELECT * FROM git_repositories WHERE id = @id;

-- name: GetGitRepositoryByName :one
SELECT * FROM git_repositories WHERE name = @name ORDER BY id LIMIT 1;

-- name: GetGitRepositoryForUpdate :one
SELECT * FROM git_repositories WHERE id = @id FOR UPDATE;

-- name: SaveGitRepository :exec
INSERT INTO git_repositories (id, name, url, auth_type, username, token, ssh_key, description, enabled, created_at, updated_at, ssh_host_key_verification, commit_author_name, commit_author_email, signing_key, signing_key_passphrase, provider, credential_id)
VALUES (@id, @name, @url, @auth_type, @username, @token, @ssh_key, @description, @enabled, @created_at, @updated_at, @ssh_host_key_verification, @commit_author_name, @commit_author_email, @signing_key, @signing_key_passphrase, @provider, @credential_id)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, url = excluded.url, auth_type = excluded.auth_type, username = excluded.username, token = excluded.token, ssh_key = excluded.ssh_key, description = excluded.description, enabled = excluded.enabled, updated_at = excluded.updated_at, ssh_host_key_verification = excluded.ssh_host_key_verification, commit_author_name = excluded.commit_author_name, commit_author_email = excluded.commit_author_email, signing_key = excluded.signing_key, signing_key_passphrase = excluded.signing_key_passphrase, provider = excluded.provider, credential_id = excluded.credential_id;

-- name: UpdateGitRepository :one
UPDATE git_repositories
SET name = COALESCE(sqlc.narg('name'), name), provider = COALESCE(sqlc.narg('provider'), provider), username = COALESCE(sqlc.narg('username'), username), enabled = COALESCE(sqlc.narg('enabled'), enabled),
  commit_author_name = COALESCE(sqlc.narg('commit_author_name'), commit_author_name), commit_author_email = COALESCE(sqlc.narg('commit_author_email'), commit_author_email),
  description = CASE WHEN CAST(@set_description AS BOOLEAN) THEN sqlc.narg('description') ELSE description END,
  url = @url, auth_type = @auth_type, credential_id = @credential_id, token = @token, ssh_key = @ssh_key, ssh_host_key_verification = @ssh_host_key_verification, signing_key = @signing_key, signing_key_passphrase = @signing_key_passphrase, updated_at = @updated_at
WHERE id = @id AND url = @checked_url AND auth_type = @checked_auth_type AND COALESCE(credential_id, '') = COALESCE(@checked_credential_id, '')
  AND COALESCE(token, '') = COALESCE(@checked_token, '') AND COALESCE(ssh_key, '') = COALESCE(@checked_ssh_key, '') AND ssh_host_key_verification = @checked_ssh_host_key_verification
  AND signing_key = @checked_signing_key AND signing_key_passphrase = @checked_signing_key_passphrase
RETURNING *;

-- name: LockGitRepositories :many
SELECT id, name FROM git_repositories WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids'))) ORDER BY id FOR UPDATE;

-- name: ListGitRepositoriesInUse :many
SELECT DISTINCT repository_id FROM gitops_syncs WHERE repository_id IN (SELECT key FROM json_each(sqlc.narg('ids'))) ORDER BY repository_id;

-- name: DeleteGitRepositories :exec
DELETE FROM git_repositories WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListGitCredentials :many
SELECT git_credentials.id, git_credentials.name, git_credentials.host, git_credentials.auth_type, git_credentials.updated_at, (SELECT COUNT(*) FROM git_repositories WHERE credential_id = git_credentials.id) AS repository_count
FROM git_credentials
WHERE (CAST(sqlc.narg('id') AS TEXT) IS NULL OR git_credentials.id = sqlc.narg('id'))
ORDER BY git_credentials.name;

-- name: ListAllGitCredentials :many
SELECT * FROM git_credentials;

-- name: GetGitCredential :one
SELECT * FROM git_credentials WHERE id = @id;

-- name: GetGitCredentialForUpdate :one
SELECT * FROM git_credentials WHERE id = @id AND managed = FALSE FOR UPDATE;

-- name: SaveGitCredential :execrows
INSERT INTO git_credentials (id, created_at, updated_at, name, host, auth_type, secret, managed)
VALUES (@id, @created_at, @updated_at, @name, @host, @auth_type, @secret, @managed)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, secret = excluded.secret, updated_at = excluded.updated_at
WHERE git_credentials.managed = excluded.managed AND git_credentials.host = excluded.host AND git_credentials.auth_type = excluded.auth_type;

-- name: ReleaseGitCredentialNames :exec
UPDATE git_credentials SET name = name || ' (' || id || ')' WHERE managed = TRUE AND name IN (SELECT key FROM json_each(sqlc.narg('names')));

-- name: DeleteGitCredential :execrows
DELETE FROM git_credentials WHERE git_credentials.id = @id AND managed = FALSE AND NOT EXISTS (SELECT 1 FROM git_repositories WHERE credential_id = git_credentials.id);

-- name: DeleteUnusedManagedGitCredentials :exec
DELETE FROM git_credentials WHERE managed = TRUE AND git_credentials.id IN (SELECT key FROM json_each(sqlc.narg('ids'))) AND NOT EXISTS (SELECT 1 FROM git_repositories WHERE credential_id = git_credentials.id);
