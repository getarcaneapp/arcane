-- name: ListEnvironments :many
SELECT * FROM environments
WHERE hidden = FALSE
  AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR api_url LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name WHEN 'Name' THEN name WHEN 'apiUrl' THEN api_url WHEN 'ApiUrl' THEN api_url WHEN 'Status' THEN status END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'enabled' THEN enabled WHEN 'Enabled' THEN enabled END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'CreatedAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name WHEN 'Name' THEN name WHEN 'apiUrl' THEN api_url WHEN 'ApiUrl' THEN api_url WHEN 'Status' THEN status END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'enabled' THEN enabled WHEN 'Enabled' THEN enabled END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'CreatedAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountEnvironments :one
SELECT COUNT(*) FROM environments
WHERE hidden = FALSE
  AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR api_url LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('enabled') AS BOOLEAN) IS NULL OR enabled = sqlc.narg('enabled'));

-- name: ListVisibleEnvironments :many
SELECT * FROM environments WHERE hidden = FALSE ORDER BY created_at, id;

-- name: ListRemoteEnvironments :many
SELECT * FROM environments WHERE id <> '0' AND enabled = TRUE AND hidden = FALSE ORDER BY name, id;

-- name: ListEnabledEnvironmentIDs :many
SELECT id FROM environments WHERE enabled = TRUE AND (CAST(@include_local AS BOOLEAN) OR id <> '0');

-- name: ListEnabledRemoteEnvironmentIDs :many
SELECT id FROM environments WHERE enabled = TRUE AND id <> '0' AND access_token IS NOT NULL AND TRIM(access_token) <> '';

-- name: ListEnvironmentNames :many
SELECT id, name FROM environments;

-- name: GetEnvironmentName :one
SELECT name FROM environments WHERE id = @id;

-- name: GetEnvironment :one
SELECT * FROM environments WHERE id = @id;

-- name: GetEnvironmentForUpdate :one
SELECT * FROM environments WHERE id = @id FOR UPDATE;

-- name: ListSwarmBindingForUpdate :many
SELECT * FROM environments WHERE id IN (@id, @parent_environment_id) ORDER BY id FOR UPDATE;

-- name: LockSwarmBindings :exec
SELECT pg_advisory_xact_lock(hashtext('environments.swarm_node_id'));

-- name: GetEnvironmentTarget :one
SELECT id, name, access_token FROM environments WHERE id = @id;

-- name: GetEnvironmentByAccessToken :one
SELECT * FROM environments WHERE access_token = @access_token ORDER BY id LIMIT 1;

-- name: GetEnvironmentByEnrollmentRequest :one
SELECT * FROM environments WHERE enrollment_request_hash = @enrollment_request_hash;

-- name: ResolveAgentToken :one
SELECT id FROM environments WHERE access_token = @access_token AND enabled = TRUE AND id <> '0' ORDER BY id LIMIT 1;

-- name: CountAgentTokens :one
SELECT COUNT(*) AS agents, COUNT(NULLIF(access_token, '')) AS with_token FROM environments WHERE id <> '0';

-- name: ListEnvironmentAccessTokens :many
SELECT id, access_token FROM environments WHERE access_token IS NOT NULL AND access_token <> '';

-- name: CreateEnvironment :one
INSERT INTO environments (id, api_url, status, enabled, last_seen, created_at, updated_at, access_token, name, api_key_id, hidden, parent_environment_id, swarm_node_id, last_agent_transport, enrollment_request_hash, swarm_manager_node_id, paired_swarm_manager_id)
VALUES (@id, CASE WHEN EXISTS (SELECT 1 FROM environments AS taken WHERE taken.id <> '0' AND LOWER(taken.api_url) = LOWER(CAST(@api_url AS TEXT))) THEN CAST(@api_url AS TEXT) || '-' || @id ELSE CAST(@api_url AS TEXT) END, @status, @enabled, @last_seen, @created_at, @updated_at, @access_token, @name, @api_key_id, @hidden, @parent_environment_id, @swarm_node_id, @last_agent_transport, @enrollment_request_hash, @swarm_manager_node_id, @paired_swarm_manager_id)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: UpdateEnvironment :one
UPDATE environments
SET name = COALESCE(sqlc.narg('name'), name), enabled = COALESCE(sqlc.narg('enabled'), enabled), failover = COALESCE(sqlc.narg('failover'), failover), status = COALESCE(sqlc.narg('status'), status), updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: UpdateLocalEnvironment :exec
UPDATE environments
SET api_url = @api_url, name = CASE WHEN name = @legacy_name THEN @name ELSE name END, updated_at = @updated_at
WHERE id = '0';

-- name: SetEnvironmentStatus :execrows
UPDATE environments
SET status = @status, last_seen = COALESCE(sqlc.narg('last_seen'), last_seen), updated_at = @updated_at
WHERE id = @id AND status <> 'pending';

-- name: SetEnvironmentConnected :exec
UPDATE environments
SET status = 'online', last_seen = @now, last_agent_transport = COALESCE(sqlc.narg('last_agent_transport'), last_agent_transport), updated_at = @now
WHERE id = @id;

-- name: RecordEnvironmentHeartbeat :execrows
UPDATE environments
SET last_seen = @now, status = 'online', updated_at = @now
WHERE id = @id AND status <> 'pending' AND (status <> 'online' OR last_seen IS NULL OR last_seen < @seen_before);

-- name: ListAgentsAwaitingEnrollment :many
SELECT name FROM environments
WHERE id <> '0' AND status = 'pending' AND (access_token IS NULL OR access_token = '')
ORDER BY name;

-- name: ListOnlineAgentIDs :many
SELECT id FROM environments WHERE id <> '0' AND enabled = TRUE AND status = 'online';

-- name: SetAgentsOffline :execrows
UPDATE environments SET status = 'offline', updated_at = @updated_at
WHERE id <> '0' AND status <> 'pending' AND status <> 'offline';

-- name: LinkEnvironmentApiKey :one
UPDATE environments
SET api_key_id = @api_key_id, access_token = @access_token, enrollment_request_hash = @enrollment_request_hash, paired_swarm_manager_id = @paired_swarm_manager_id, status = 'pending', last_seen = NULL, updated_at = @updated_at
WHERE id = @id AND api_key_id IS NOT DISTINCT FROM sqlc.narg('previous_api_key_id')
RETURNING *;

-- name: ClearEnvironmentEnrollmentRequest :exec
UPDATE environments SET enrollment_request_hash = NULL, updated_at = @updated_at WHERE id = @id;

-- name: SetPairedSwarmManager :one
UPDATE environments SET paired_swarm_manager_id = @paired_swarm_manager_id, updated_at = @updated_at
WHERE id = @id AND api_key_id = @api_key_id AND enabled = TRUE
RETURNING *;

-- name: ListRetirableSwarmAgents :many
SELECT * FROM environments
WHERE parent_environment_id = @parent_environment_id AND swarm_manager_node_id IS NOT NULL AND swarm_node_id IS NOT NULL
  AND enabled = TRUE AND hidden = FALSE AND status = 'offline'
  AND (CAST(sqlc.narg('swarm_manager_node_id') AS TEXT) IS NULL OR swarm_manager_node_id = sqlc.narg('swarm_manager_node_id'));

-- name: RetireSwarmAgent :one
UPDATE environments
SET enabled = FALSE, hidden = TRUE, parent_environment_id = NULL, swarm_node_id = NULL, swarm_manager_node_id = NULL, updated_at = @updated_at
WHERE id = @id AND parent_environment_id = @parent_environment_id AND swarm_node_id = @swarm_node_id AND swarm_manager_node_id = @swarm_manager_node_id
  AND enabled = TRUE AND hidden = FALSE AND status = 'offline'
RETURNING *;

-- name: ListChildEnvironments :many
SELECT * FROM environments WHERE parent_environment_id = @parent_environment_id;

-- name: CountSwarmNodeEnvironments :one
SELECT COUNT(*) FROM environments WHERE swarm_node_id = @swarm_node_id;

-- name: GetSwarmNodeBinding :one
SELECT id FROM environments WHERE hidden = FALSE AND parent_environment_id = @parent_environment_id AND swarm_node_id = @swarm_node_id;

-- name: GetSwarmNodeEnvironment :one
SELECT * FROM environments
WHERE parent_environment_id = @parent_environment_id AND swarm_node_id = @swarm_node_id
ORDER BY hidden, id
LIMIT 1;

-- name: GetHiddenSwarmNodeEnvironmentID :one
SELECT id FROM environments
WHERE hidden = TRUE AND parent_environment_id = @parent_environment_id AND swarm_node_id = @swarm_node_id
ORDER BY id
LIMIT 1;

-- name: BindSwarmNode :one
UPDATE environments
SET parent_environment_id = @parent_environment_id, swarm_node_id = @swarm_node_id, swarm_manager_node_id = NULL, updated_at = @updated_at
WHERE id = @id
RETURNING *;

-- name: DetachSwarmNode :exec
UPDATE environments
SET parent_environment_id = NULL, swarm_node_id = NULL, swarm_manager_node_id = NULL, updated_at = @updated_at
WHERE hidden = FALSE AND parent_environment_id = @parent_environment_id AND swarm_node_id = @swarm_node_id;

-- name: DetachChildEnvironments :many
UPDATE environments
SET enabled = (enabled AND NOT hidden), parent_environment_id = NULL, swarm_node_id = NULL, swarm_manager_node_id = NULL, updated_at = @updated_at
WHERE parent_environment_id = @parent_environment_id
RETURNING id, hidden;

-- name: LockEnvironmentVariables :exec
SELECT id FROM global_variables
WHERE all_environments = FALSE AND id IN (SELECT global_variable_id FROM global_variable_environments WHERE global_variable_environments.environment_id = @environment_id)
ORDER BY id
FOR UPDATE;

-- name: LockEnvironmentProviders :exec
SELECT id FROM providers
WHERE all_environments = FALSE AND id IN (SELECT provider_id FROM provider_environments WHERE provider_environments.environment_id = @environment_id)
ORDER BY id
FOR UPDATE;

-- name: ListEnvironmentRoleUsers :many
SELECT user_role_assignments.user_id FROM user_role_assignments WHERE user_role_assignments.environment_id = @environment_id
UNION
SELECT group_members.user_id FROM group_members
JOIN group_role_assignments ON group_role_assignments.group_id = group_members.group_id
WHERE group_role_assignments.environment_id = @environment_id;

-- name: LockEnvironmentGitOpsProjects :exec
SELECT id FROM projects
WHERE gitops_managed_by IN (SELECT gitops_syncs.id FROM gitops_syncs WHERE gitops_syncs.environment_id = @environment_id)
  OR projects.id IN (SELECT gitops_syncs.project_id FROM gitops_syncs WHERE gitops_syncs.environment_id = @environment_id)
ORDER BY id
FOR UPDATE;

-- name: DeleteEnvironmentGitOpsSyncs :many
DELETE FROM gitops_syncs WHERE environment_id = @environment_id RETURNING id;

-- name: ClearProjectGitOpsLinks :exec
UPDATE projects SET gitops_managed_by = NULL WHERE gitops_managed_by IN (SELECT key FROM json_each(sqlc.narg('sync_ids')));

-- name: DeleteEnvironmentFederatedCredentials :many
DELETE FROM federated_credentials WHERE environment_id = @environment_id RETURNING identity_user_id;

-- name: DeleteUsers :exec
DELETE FROM users WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: DeleteEnvironmentVariables :exec
DELETE FROM global_variables
WHERE all_environments = FALSE
  AND id IN (SELECT global_variable_id FROM global_variable_environments WHERE global_variable_environments.environment_id = @environment_id)
  AND id NOT IN (SELECT global_variable_id FROM global_variable_environments WHERE global_variable_environments.environment_id <> @environment_id);

-- name: DeleteEnvironmentProviders :exec
DELETE FROM providers
WHERE all_environments = FALSE
  AND id IN (SELECT provider_id FROM provider_environments WHERE provider_environments.environment_id = @environment_id)
  AND id NOT IN (SELECT provider_id FROM provider_environments WHERE provider_environments.environment_id <> @environment_id);

-- name: DeleteEnvironment :exec
DELETE FROM environments WHERE id = @id;
