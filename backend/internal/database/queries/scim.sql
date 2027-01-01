-- name: ListScimUsers :many
SELECT * FROM users
WHERE is_service_account = FALSE AND scim_external_id IS NOT NULL
  AND (CAST(sqlc.narg('username') AS TEXT) IS NULL OR casefold(username) = casefold(sqlc.narg('username')))
  AND (CAST(sqlc.narg('external_id') AS TEXT) IS NULL OR scim_external_id = sqlc.narg('external_id'))
ORDER BY created_at, id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountScimUsers :one
SELECT COUNT(*) FROM users
WHERE is_service_account = FALSE AND scim_external_id IS NOT NULL
  AND (CAST(sqlc.narg('username') AS TEXT) IS NULL OR casefold(username) = casefold(sqlc.narg('username')))
  AND (CAST(sqlc.narg('external_id') AS TEXT) IS NULL OR scim_external_id = sqlc.narg('external_id'));

-- name: ListScimGroups :many
SELECT * FROM groups
WHERE scim_external_id IS NOT NULL
  AND (CAST(sqlc.narg('name') AS TEXT) IS NULL OR casefold(name) = casefold(sqlc.narg('name')))
  AND (CAST(sqlc.narg('external_id') AS TEXT) IS NULL OR scim_external_id = sqlc.narg('external_id'))
ORDER BY created_at, id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountScimGroups :one
SELECT COUNT(*) FROM groups
WHERE scim_external_id IS NOT NULL
  AND (CAST(sqlc.narg('name') AS TEXT) IS NULL OR casefold(name) = casefold(sqlc.narg('name')))
  AND (CAST(sqlc.narg('external_id') AS TEXT) IS NULL OR scim_external_id = sqlc.narg('external_id'));

-- name: ListMembersOfGroups :many
SELECT group_id, user_id FROM group_members
WHERE group_id IN (SELECT key FROM json_each(sqlc.narg('group_ids'))) AND source = @source
ORDER BY created_at, id;
