-- name: CreateSession :exec
INSERT INTO user_sessions (id, user_id, refresh_token_hash, user_agent, ip_address, created_at, updated_at, last_used_at, expires_at, revoked_at, source, federated_credential_id, mfa_method, mfa_verified_at)
VALUES (@id, @user_id, @refresh_token_hash, @user_agent, @ip_address, @created_at, @updated_at, @last_used_at, @expires_at, @revoked_at, @source, @federated_credential_id, @mfa_method, @mfa_verified_at);

-- name: GetSession :one
SELECT * FROM user_sessions WHERE id = @id;

-- name: RotateSession :execrows
UPDATE user_sessions
SET refresh_token_hash = @refresh_token_hash, last_used_at = @last_used_at, updated_at = @updated_at, user_agent = @user_agent, ip_address = @ip_address
WHERE id = @id AND refresh_token_hash = @checked_refresh_token_hash AND revoked_at IS NULL;

-- name: RevokeSession :exec
UPDATE user_sessions SET revoked_at = @now, updated_at = @now WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeUserSessions :exec
UPDATE user_sessions SET revoked_at = @now, updated_at = @now WHERE user_id = @user_id AND revoked_at IS NULL AND id <> @except_id;

-- name: RevokeFederatedSessions :exec
UPDATE user_sessions SET revoked_at = @now, updated_at = @now
WHERE (user_id = @user_id OR federated_credential_id = @federated_credential_id) AND revoked_at IS NULL;

-- name: DeleteExpiredSessions :execrows
DELETE FROM user_sessions WHERE expires_at < @now OR revoked_at < @revoked_before;

-- name: GetLoginUserForUpdate :one
SELECT disabled, password_hash FROM users WHERE id = @id FOR UPDATE;

-- name: GetFederatedLoginForUpdate :one
SELECT federated_credentials.enabled, users.disabled
FROM federated_credentials JOIN users ON users.id = federated_credentials.identity_user_id
WHERE federated_credentials.id = @id AND users.id = @user_id
FOR UPDATE;
