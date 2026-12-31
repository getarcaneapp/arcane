-- name: ListFederatedCredentials :many
SELECT sqlc.embed(federated_credentials), users.username AS service_username, roles.name AS role_name, environments.name AS environment_name
FROM federated_credentials
JOIN users ON users.id = federated_credentials.identity_user_id
JOIN roles ON roles.id = federated_credentials.role_id
LEFT JOIN environments ON environments.id = federated_credentials.environment_id
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR federated_credentials.name LIKE sqlc.narg('search') OR COALESCE(federated_credentials.description, '') LIKE sqlc.narg('search') OR federated_credentials.issuer_url LIKE sqlc.narg('search') OR federated_credentials.subject_match LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN federated_credentials.name WHEN 'issuerUrl' THEN federated_credentials.issuer_url WHEN 'subjectMatch' THEN federated_credentials.subject_match END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'enabled' THEN federated_credentials.enabled END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'lastUsedAt' THEN federated_credentials.last_used_at WHEN 'expiresAt' THEN federated_credentials.expires_at WHEN 'createdAt' THEN federated_credentials.created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN federated_credentials.name WHEN 'issuerUrl' THEN federated_credentials.issuer_url WHEN 'subjectMatch' THEN federated_credentials.subject_match END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'enabled' THEN federated_credentials.enabled END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'lastUsedAt' THEN federated_credentials.last_used_at WHEN 'expiresAt' THEN federated_credentials.expires_at WHEN 'createdAt' THEN federated_credentials.created_at END,
  federated_credentials.id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountFederatedCredentials :one
SELECT COUNT(*) FROM federated_credentials
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search') OR issuer_url LIKE sqlc.narg('search') OR subject_match LIKE sqlc.narg('search'));

-- name: GetFederatedCredential :one
SELECT sqlc.embed(federated_credentials), users.username AS service_username, roles.name AS role_name, environments.name AS environment_name
FROM federated_credentials
JOIN users ON users.id = federated_credentials.identity_user_id
JOIN roles ON roles.id = federated_credentials.role_id
LEFT JOIN environments ON environments.id = federated_credentials.environment_id
WHERE federated_credentials.id = @id;

-- name: GetFederatedCredentialForUpdate :one
SELECT * FROM federated_credentials WHERE id = @id FOR UPDATE;

-- name: ListEnabledFederatedCredentials :many
SELECT * FROM federated_credentials WHERE issuer_url = @issuer_url AND enabled = TRUE;

-- name: SaveFederatedCredential :exec
INSERT INTO federated_credentials (id, name, description, enabled, issuer_url, audiences, subject_claim, subject_match, match_type, role_id, environment_id, identity_user_id, token_ttl_seconds, last_used_at, expires_at, created_at, updated_at)
VALUES (@id, @name, @description, @enabled, @issuer_url, @audiences, @subject_claim, @subject_match, @match_type, @role_id, @environment_id, @identity_user_id, @token_ttl_seconds, @last_used_at, @expires_at, @created_at, @updated_at)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, description = excluded.description, enabled = excluded.enabled, issuer_url = excluded.issuer_url, audiences = excluded.audiences, subject_claim = excluded.subject_claim, subject_match = excluded.subject_match, match_type = excluded.match_type, role_id = excluded.role_id, environment_id = excluded.environment_id, token_ttl_seconds = excluded.token_ttl_seconds, expires_at = excluded.expires_at, updated_at = excluded.updated_at;

-- name: SetFederatedCredentialLastUsed :exec
UPDATE federated_credentials SET last_used_at = @now, updated_at = @now
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < @used_before);

-- name: CreateFederatedTokenReplay :exec
INSERT INTO federated_token_replays (id, token_hash, issuer_url, expires_at, created_at, updated_at)
VALUES (@id, @token_hash, @issuer_url, @expires_at, @created_at, @updated_at);

-- name: DeleteExpiredFederatedTokenReplays :exec
DELETE FROM federated_token_replays WHERE expires_at < @now;
