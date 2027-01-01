-- name: ListUsers :many
SELECT * FROM users
WHERE is_service_account = FALSE
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR username LIKE sqlc.narg('search') OR COALESCE(email, '') LIKE sqlc.narg('search') OR COALESCE(display_name, '') LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'username' THEN username WHEN 'displayName' THEN display_name WHEN 'email' THEN email END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'lastLogin' THEN last_login WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'username' THEN username WHEN 'displayName' THEN display_name WHEN 'email' THEN email END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'lastLogin' THEN last_login WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountUsers :one
SELECT COUNT(*) FROM users
WHERE is_service_account = FALSE
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR username LIKE sqlc.narg('search') OR COALESCE(email, '') LIKE sqlc.narg('search') OR COALESCE(display_name, '') LIKE sqlc.narg('search'));

-- name: HasUsers :one
SELECT EXISTS (SELECT 1 FROM users);

-- name: GetUser :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = @username;

-- name: GetUserByOidcSubject :one
SELECT * FROM users WHERE oidc_subject_id = @oidc_subject_id;

-- name: ListUsersByEmail :many
SELECT * FROM users WHERE LOWER(email) = LOWER(@email) LIMIT 2;

-- name: GetUserForUpdate :one
SELECT * FROM users WHERE id = @id FOR UPDATE;

-- name: ListUsersForUpdate :many
SELECT * FROM users WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids'))) ORDER BY id FOR UPDATE;

-- name: LockUsername :exec
SELECT pg_advisory_lock_shared(hashtext('users.claims'), 1), pg_advisory_unlock_shared(hashtext('users.claims'), 1),
  pg_advisory_xact_lock_shared(hashtext('users.claims'), 0), pg_advisory_xact_lock(hashtext('users.username'), hashtext(LOWER(@username)));

-- name: UsernameTaken :one
SELECT EXISTS (SELECT 1 FROM users WHERE casefold(username) = casefold(CAST(@username AS TEXT)) AND id <> @except_id);

-- name: LockUserEmail :exec
SELECT pg_advisory_xact_lock_shared(hashtext('users.claims'), 0), pg_advisory_xact_lock(hashtext(LOWER(@email)));

-- name: UserEmailTaken :one
SELECT EXISTS (SELECT 1 FROM users WHERE LOWER(email) = LOWER(@email) AND id <> @except_id);

-- name: CreateUser :exec
INSERT INTO users (id, username, password_hash, display_name, email, roles, oidc_subject_id, last_login, created_at, updated_at, oidc_access_token, oidc_refresh_token, oidc_access_token_expires_at, locale, requires_password_change, is_service_account, font_size, has_avatar, time_format, preferences, passkey_mfa_enabled, backdrop_hash, ldap_id, disabled, scim_external_id, scim_email_type, scim_given_name, scim_family_name)
VALUES (@id, @username, @password_hash, @display_name, @email, @roles, @oidc_subject_id, @last_login, @created_at, @updated_at, @oidc_access_token, @oidc_refresh_token, @oidc_access_token_expires_at, @locale, @requires_password_change, @is_service_account, @font_size, @has_avatar, @time_format, @preferences, @passkey_mfa_enabled, @backdrop_hash, @ldap_id, @disabled, @scim_external_id, @scim_email_type, @scim_given_name, @scim_family_name);

-- name: UpdateUserProfile :one
UPDATE users
SET username = @username, display_name = @display_name, email = @email, locale = @locale, time_format = @time_format, font_size = @font_size, preferences = @preferences, updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: UpdateProvisionedUser :one
UPDATE users
SET username = @username, display_name = @display_name, email = @email, scim_external_id = @scim_external_id, scim_email_type = @scim_email_type, scim_given_name = @scim_given_name, scim_family_name = @scim_family_name, disabled = @disabled, updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: LinkUserOidcSubject :one
UPDATE users
SET oidc_subject_id = @oidc_subject_id, display_name = @display_name, email = @email, last_login = @last_login, oidc_access_token = @oidc_access_token, oidc_refresh_token = @oidc_refresh_token, oidc_access_token_expires_at = @oidc_access_token_expires_at, updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: SetUserPassword :one
UPDATE users SET password_hash = @password_hash, requires_password_change = FALSE, updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: SetUserLastLogin :exec
UPDATE users SET last_login = @last_login, updated_at = @updated_at WHERE id = @id;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = @id;

-- name: SetUserHasAvatar :execrows
UPDATE users SET has_avatar = @has_avatar, updated_at = @updated_at WHERE id = @id;

-- name: GetUserAvatar :one
SELECT * FROM user_avatars WHERE user_id = @user_id;

-- name: SaveUserAvatar :exec
INSERT INTO user_avatars (user_id, data, mime_type)
VALUES (@user_id, @data, @mime_type)
ON CONFLICT (user_id) DO UPDATE SET data = excluded.data, mime_type = excluded.mime_type;

-- name: DeleteUserAvatar :exec
DELETE FROM user_avatars WHERE user_id = @user_id;

-- name: SetUserBackdropHash :execrows
UPDATE users SET backdrop_hash = @backdrop_hash, updated_at = @updated_at WHERE id = @id;

-- name: GetUserBackdrop :one
SELECT * FROM user_backdrops WHERE user_id = @user_id;

-- name: SaveUserBackdrop :exec
INSERT INTO user_backdrops (user_id, data, mime_type)
VALUES (@user_id, @data, @mime_type)
ON CONFLICT (user_id) DO UPDATE SET data = excluded.data, mime_type = excluded.mime_type;

-- name: DeleteUserBackdrop :exec
DELETE FROM user_backdrops WHERE user_id = @user_id;

-- name: ListUserGroups :many
SELECT group_members.user_id, group_members.source, groups.id, groups.name
FROM group_members JOIN groups ON groups.id = group_members.group_id
WHERE group_members.user_id IN (SELECT key FROM json_each(sqlc.narg('user_ids')))
ORDER BY groups.name, group_members.source;

-- name: ListUserGroupRoles :many
SELECT sqlc.embed(group_role_assignments), roles.name AS role_name
FROM group_role_assignments JOIN roles ON roles.id = group_role_assignments.role_id
WHERE group_role_assignments.group_id IN (
  SELECT group_members.group_id FROM group_members WHERE group_members.user_id IN (SELECT key FROM json_each(sqlc.narg('user_ids')))
)
ORDER BY group_role_assignments.source, group_role_assignments.role_id;
