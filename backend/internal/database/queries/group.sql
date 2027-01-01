-- name: ListGroups :many
SELECT * FROM groups
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountGroups :one
SELECT COUNT(*) FROM groups
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR COALESCE(description, '') LIKE sqlc.narg('search'));

-- name: GetGroup :one
SELECT * FROM groups WHERE id = @id;

-- name: GetGroupForUpdate :one
SELECT * FROM groups WHERE id = @id FOR UPDATE;

-- name: CreateGroup :exec
INSERT INTO groups (id, name, description, created_at, updated_at, scim_external_id)
VALUES (@id, @name, @description, @created_at, @updated_at, @scim_external_id);

-- name: UpdateGroup :exec
UPDATE groups SET name = @name, description = @description, updated_at = @updated_at, scim_external_id = @scim_external_id WHERE id = @id;

-- name: DeleteGroup :exec
DELETE FROM groups WHERE id = @id;

-- name: CountGroupAccess :many
SELECT id,
  (SELECT COUNT(DISTINCT group_members.user_id) FROM group_members WHERE group_members.group_id = groups.id) AS member_count,
  (SELECT COUNT(*) FROM group_role_assignments WHERE group_role_assignments.group_id = groups.id) AS role_assignment_count
FROM groups WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListGroupMembers :many
SELECT sqlc.embed(group_members), users.username, users.display_name, users.email
FROM group_members JOIN users ON users.id = group_members.user_id
WHERE group_members.group_id = @group_id
ORDER BY users.username, group_members.source;

-- name: ListGroupMemberIDs :many
SELECT user_id FROM group_members WHERE group_id = @group_id AND source = @source ORDER BY created_at, id;

-- name: ListGroupUsersForUpdate :many
SELECT id FROM users
WHERE id IN (SELECT group_members.user_id FROM group_members WHERE group_members.group_id = @group_id)
ORDER BY id
FOR UPDATE;

-- name: CreateGroupMember :exec
INSERT INTO group_members (id, group_id, user_id, source, created_at, updated_at)
VALUES (@id, @group_id, @user_id, @source, @created_at, @updated_at);

-- name: DeleteGroupMembers :exec
DELETE FROM group_members WHERE group_id = @group_id AND source = @source;

-- name: DeleteUserGroupMemberships :exec
DELETE FROM group_members WHERE user_id = @user_id AND source = @source;

-- name: ListGroupRoleAssignments :many
SELECT * FROM group_role_assignments WHERE group_id = @group_id ORDER BY source, role_id;

-- name: CreateGroupRoleAssignment :exec
INSERT INTO group_role_assignments (id, group_id, role_id, environment_id, source, created_at, updated_at, resource_type, resource_id)
VALUES (@id, @group_id, @role_id, @environment_id, @source, @created_at, @updated_at, @resource_type, @resource_id);

-- name: DeleteGroupRoleAssignments :exec
DELETE FROM group_role_assignments WHERE group_id = @group_id AND source = @source;

-- name: ListGroupIdpMappings :many
SELECT * FROM group_idp_mappings
WHERE (CAST(sqlc.narg('group_id') AS TEXT) IS NULL OR group_id = sqlc.narg('group_id'))
ORDER BY claim_value, group_id;

-- name: ListGroupClaims :many
SELECT group_id, claim_value FROM group_idp_mappings;

-- name: GetGroupIdpMappingForUpdate :one
SELECT * FROM group_idp_mappings WHERE id = @id FOR UPDATE;

-- name: CreateGroupIdpMapping :exec
INSERT INTO group_idp_mappings (id, claim_value, group_id, source, created_at, updated_at)
VALUES (@id, @claim_value, @group_id, @source, @created_at, @updated_at);

-- name: DeleteGroupIdpMapping :exec
DELETE FROM group_idp_mappings WHERE id = @id;
