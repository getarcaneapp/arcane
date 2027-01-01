-- name: ListGitOpsSyncs :many
SELECT id, name, repository_id, branch, compose_path, project_name, project_id, auto_sync, sync_interval, last_sync_at, last_sync_status, last_sync_error, last_sync_commit, environment_id, created_at, updated_at, sync_directory, synced_files, max_sync_files, max_sync_total_size, max_sync_binary_size, target_type, pre_deploy_script_path, pre_deploy_runner_image, pre_deploy_env, pre_deploy_extra_mounts, pre_deploy_timeout_sec, pre_deploy_network_mode, pre_deploy_last_run_at, pre_deploy_last_run_status, pre_deploy_last_run_output, pull_image_after_sync, redeploy_after_sync, mode, backup_directory, backup_paths, backup_on_save, backup_pending, backup_pending_since, backup_conflict, backup_failure_reason, last_backup_at, pending_redeploy, compose_override_path, env_content, redeploy_policy, drift, commit_message, applied_env_content, parent_sync_id, discover_path, discover_include, discover_exclude, discover_prune FROM gitops_syncs
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))) OR project_id IN (SELECT key FROM json_each(sqlc.narg('access_project_ids'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR branch LIKE sqlc.narg('search') OR compose_path LIKE sqlc.narg('search') OR backup_directory LIKE sqlc.narg('search') OR discover_path LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('auto_sync') AS BOOLEAN) IS NULL OR auto_sync = sqlc.narg('auto_sync'))
  AND (CAST(sqlc.narg('modes') AS JSON) IS NULL OR mode IN (SELECT key FROM json_each(sqlc.narg('modes'))))
  AND (CAST(sqlc.narg('repository_ids') AS JSON) IS NULL OR repository_id IN (SELECT key FROM json_each(sqlc.narg('repository_ids'))))
  AND (CAST(sqlc.narg('project_ids') AS JSON) IS NULL OR project_id IN (SELECT key FROM json_each(sqlc.narg('project_ids'))))
  AND (CAST(sqlc.narg('parent_sync_ids') AS JSON) IS NULL OR parent_sync_id IN (SELECT key FROM json_each(sqlc.narg('parent_sync_ids'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'projectId' THEN project_id WHEN 'projectID' THEN project_id WHEN 'environmentId' THEN environment_id WHEN 'environmentID' THEN environment_id WHEN 'repositoryId' THEN repository_id WHEN 'repositoryID' THEN repository_id WHEN 'name' THEN name WHEN 'branch' THEN branch WHEN 'composePath' THEN compose_path WHEN 'projectName' THEN project_name WHEN 'mode' THEN mode WHEN 'backupDirectory' THEN backup_directory WHEN 'discoverPath' THEN discover_path WHEN 'preDeployLastRunStatus' THEN pre_deploy_last_run_status END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'syncInterval' THEN sync_interval END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'autoSync' THEN auto_sync END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'lastSyncAt' THEN last_sync_at WHEN 'lastBackupAt' THEN last_backup_at WHEN 'preDeployLastRunAt' THEN pre_deploy_last_run_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'projectId' THEN project_id WHEN 'projectID' THEN project_id WHEN 'environmentId' THEN environment_id WHEN 'environmentID' THEN environment_id WHEN 'repositoryId' THEN repository_id WHEN 'repositoryID' THEN repository_id WHEN 'name' THEN name WHEN 'branch' THEN branch WHEN 'composePath' THEN compose_path WHEN 'projectName' THEN project_name WHEN 'mode' THEN mode WHEN 'backupDirectory' THEN backup_directory WHEN 'discoverPath' THEN discover_path WHEN 'preDeployLastRunStatus' THEN pre_deploy_last_run_status END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'syncInterval' THEN sync_interval END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'autoSync' THEN auto_sync END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'lastSyncAt' THEN last_sync_at WHEN 'lastBackupAt' THEN last_backup_at WHEN 'preDeployLastRunAt' THEN pre_deploy_last_run_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountGitOpsSyncs :one
SELECT COUNT(*) AS total,
  COUNT(CASE WHEN auto_sync = TRUE THEN 1 END) AS active,
  COUNT(CASE WHEN last_sync_status = 'success' THEN 1 END) AS successful,
  COUNT(CASE WHEN mode = 'backup' THEN 1 END) AS backups,
  COUNT(CASE WHEN mode = 'bidirectional' THEN 1 END) AS bidirectional,
  COUNT(CASE WHEN mode = 'discover' THEN 1 END) AS discover
FROM gitops_syncs
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))) OR project_id IN (SELECT key FROM json_each(sqlc.narg('access_project_ids'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR branch LIKE sqlc.narg('search') OR compose_path LIKE sqlc.narg('search') OR backup_directory LIKE sqlc.narg('search') OR discover_path LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('auto_sync') AS BOOLEAN) IS NULL OR auto_sync = sqlc.narg('auto_sync'))
  AND (CAST(sqlc.narg('modes') AS JSON) IS NULL OR mode IN (SELECT key FROM json_each(sqlc.narg('modes'))))
  AND (CAST(sqlc.narg('repository_ids') AS JSON) IS NULL OR repository_id IN (SELECT key FROM json_each(sqlc.narg('repository_ids'))))
  AND (CAST(sqlc.narg('project_ids') AS JSON) IS NULL OR project_id IN (SELECT key FROM json_each(sqlc.narg('project_ids'))))
  AND (CAST(sqlc.narg('parent_sync_ids') AS JSON) IS NULL OR parent_sync_id IN (SELECT key FROM json_each(sqlc.narg('parent_sync_ids'))));

-- name: GetGitOpsSync :one
SELECT * FROM gitops_syncs WHERE id = @id;

-- name: GetGitOpsSyncForUpdate :one
SELECT * FROM gitops_syncs WHERE id = @id FOR UPDATE;

-- name: LockGitOpsSync :one
SELECT id FROM gitops_syncs WHERE id = @id FOR UPDATE;

-- name: GetGitOpsSyncEnv :one
SELECT compose_path, env_content, applied_env_content FROM gitops_syncs WHERE id = @id;

-- name: GetGitOpsComposePath :one
SELECT compose_path FROM gitops_syncs WHERE id = @id;

-- name: ListGitOpsSyncSources :many
SELECT id, compose_path, mode, last_sync_commit FROM gitops_syncs
WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: GetProjectGitSource :one
SELECT gitops_syncs.last_sync_commit, gitops_syncs.mode, git_repositories.url, git_repositories.provider
FROM gitops_syncs LEFT JOIN git_repositories ON git_repositories.id = gitops_syncs.repository_id
WHERE gitops_syncs.id = @id;

-- name: GetProjectGitOpsSync :one
SELECT * FROM gitops_syncs WHERE project_id = @project_id ORDER BY id LIMIT 1;

-- name: ListAutoSyncJobs :many
SELECT id, environment_id, sync_interval, last_sync_at, mode, backup_pending FROM gitops_syncs
WHERE auto_sync = TRUE AND environment_id IN (SELECT id FROM environments);

-- name: ListDirectoryGitOpsSyncs :many
SELECT * FROM gitops_syncs WHERE sync_directory = TRUE AND mode <> 'discover';

-- name: ListDiscoverableGitOpsSyncs :many
SELECT * FROM gitops_syncs
WHERE environment_id = @environment_id AND (parent_sync_id = @parent_sync_id OR (repository_id = @repository_id AND branch = @branch));

-- name: ListDiscoveredGitOpsSyncs :many
SELECT * FROM gitops_syncs WHERE parent_sync_id = @parent_sync_id;

-- name: ListDiscoveredComposePaths :many
SELECT id, compose_path FROM gitops_syncs WHERE parent_sync_id = @parent_sync_id;

-- name: ListGitOpsDrift :many
SELECT drift FROM gitops_syncs WHERE mode NOT IN ('backup', 'discover');

-- name: ListProjectGitBackups :many
SELECT id, environment_id, backup_on_save FROM gitops_syncs
WHERE mode IN ('backup', 'bidirectional') AND project_id = @project_id;

-- name: CountProjectGitBackups :one
SELECT COUNT(*) FROM gitops_syncs WHERE mode IN ('backup', 'bidirectional') AND project_id = @project_id;

-- name: ListGitBackupDirectories :many
SELECT backup_directory FROM gitops_syncs
WHERE mode IN ('backup', 'bidirectional') AND repository_id = @repository_id AND branch = @branch AND id <> @excluded_id;

-- name: CreateGitOpsSync :exec
INSERT INTO gitops_syncs (id, name, repository_id, branch, compose_path, project_name, project_id, auto_sync, sync_interval, last_sync_at, last_sync_status, last_sync_error, last_sync_commit, environment_id, created_at, updated_at, sync_directory, synced_files, max_sync_files, max_sync_total_size, max_sync_binary_size, target_type, pre_deploy_script_path, pre_deploy_runner_image, pre_deploy_env, pre_deploy_extra_mounts, pre_deploy_timeout_sec, pre_deploy_network_mode, pre_deploy_last_run_at, pre_deploy_last_run_status, pre_deploy_last_run_output, pull_image_after_sync, redeploy_after_sync, mode, backup_directory, backup_paths, backup_on_save, backup_pending, backup_pending_since, backup_conflict, backup_failure_reason, last_backup_at, last_backup_snapshot, pending_redeploy, compose_override_path, env_content, redeploy_policy, managed_hashes, deployed_services, drift, commit_message, applied_env_content, parent_sync_id, discover_path, discover_include, discover_exclude, discover_prune)
VALUES (@id, @name, @repository_id, @branch, @compose_path, @project_name, @project_id, @auto_sync, @sync_interval, @last_sync_at, @last_sync_status, @last_sync_error, @last_sync_commit, @environment_id, @created_at, @updated_at, @sync_directory, @synced_files, @max_sync_files, @max_sync_total_size, @max_sync_binary_size, @target_type, @pre_deploy_script_path, @pre_deploy_runner_image, @pre_deploy_env, @pre_deploy_extra_mounts, @pre_deploy_timeout_sec, @pre_deploy_network_mode, @pre_deploy_last_run_at, @pre_deploy_last_run_status, @pre_deploy_last_run_output, @pull_image_after_sync, @redeploy_after_sync, @mode, @backup_directory, @backup_paths, @backup_on_save, @backup_pending, @backup_pending_since, @backup_conflict, @backup_failure_reason, @last_backup_at, @last_backup_snapshot, @pending_redeploy, @compose_override_path, @env_content, @redeploy_policy, @managed_hashes, @deployed_services, @drift, @commit_message, @applied_env_content, @parent_sync_id, @discover_path, @discover_include, @discover_exclude, @discover_prune);

-- name: UpdateGitOpsSync :exec
UPDATE gitops_syncs
SET name = COALESCE(sqlc.narg('name'), name),
  repository_id = COALESCE(sqlc.narg('repository_id'), repository_id),
  branch = COALESCE(sqlc.narg('branch'), branch),
  compose_path = COALESCE(sqlc.narg('compose_path'), compose_path),
  compose_override_path = COALESCE(sqlc.narg('compose_override_path'), compose_override_path),
  target_type = COALESCE(CAST(sqlc.narg('target_type') AS TEXT), target_type),
  project_name = COALESCE(sqlc.narg('project_name'), project_name),
  auto_sync = COALESCE(sqlc.narg('auto_sync'), auto_sync),
  sync_interval = COALESCE(CAST(sqlc.narg('sync_interval') AS BIGINT), sync_interval),
  sync_directory = COALESCE(sqlc.narg('sync_directory'), sync_directory),
  pull_image_after_sync = COALESCE(sqlc.narg('pull_image_after_sync'), pull_image_after_sync),
  redeploy_policy = COALESCE(sqlc.narg('redeploy_policy'), redeploy_policy),
  redeploy_after_sync = COALESCE(sqlc.narg('redeploy_after_sync'), redeploy_after_sync),
  max_sync_files = COALESCE(CAST(sqlc.narg('max_sync_files') AS BIGINT), max_sync_files),
  max_sync_total_size = COALESCE(sqlc.narg('max_sync_total_size'), max_sync_total_size),
  max_sync_binary_size = COALESCE(sqlc.narg('max_sync_binary_size'), max_sync_binary_size),
  discover_path = COALESCE(sqlc.narg('discover_path'), discover_path),
  discover_prune = COALESCE(sqlc.narg('discover_prune'), discover_prune),
  pre_deploy_timeout_sec = COALESCE(CAST(sqlc.narg('pre_deploy_timeout_sec') AS BIGINT), pre_deploy_timeout_sec),
  pre_deploy_network_mode = COALESCE(sqlc.narg('pre_deploy_network_mode'), pre_deploy_network_mode),
  backup_on_save = COALESCE(sqlc.narg('backup_on_save'), backup_on_save),
  commit_message = COALESCE(sqlc.narg('commit_message'), commit_message),
  last_sync_status = COALESCE(sqlc.narg('last_sync_status'), last_sync_status),
  env_content = CASE WHEN CAST(@set_env_content AS BOOLEAN) THEN sqlc.narg('env_content') ELSE env_content END,
  discover_include = CASE WHEN CAST(@set_discover_include AS BOOLEAN) THEN sqlc.narg('discover_include') ELSE discover_include END,
  discover_exclude = CASE WHEN CAST(@set_discover_exclude AS BOOLEAN) THEN sqlc.narg('discover_exclude') ELSE discover_exclude END,
  pre_deploy_script_path = CASE WHEN CAST(@set_pre_deploy_script_path AS BOOLEAN) THEN sqlc.narg('pre_deploy_script_path') ELSE pre_deploy_script_path END,
  pre_deploy_runner_image = CASE WHEN CAST(@set_pre_deploy_runner_image AS BOOLEAN) THEN sqlc.narg('pre_deploy_runner_image') ELSE pre_deploy_runner_image END,
  pre_deploy_env = CASE WHEN CAST(@set_pre_deploy_env AS BOOLEAN) THEN sqlc.narg('pre_deploy_env') ELSE pre_deploy_env END,
  pre_deploy_extra_mounts = CASE WHEN CAST(@set_pre_deploy_extra_mounts AS BOOLEAN) THEN sqlc.narg('pre_deploy_extra_mounts') ELSE pre_deploy_extra_mounts END,
  backup_paths = CASE WHEN CAST(@set_backup_paths AS BOOLEAN) THEN sqlc.narg('backup_paths') ELSE backup_paths END,
  pending_redeploy = CASE WHEN CAST(@clear_pending_redeploy AS BOOLEAN) THEN FALSE ELSE pending_redeploy END,
  last_backup_snapshot = CASE WHEN CAST(@clear_backup_snapshot AS BOOLEAN) THEN NULL ELSE last_backup_snapshot END,
  backup_conflict = CASE WHEN CAST(@clear_backup_failure AS BOOLEAN) THEN FALSE ELSE backup_conflict END,
  backup_failure_reason = CASE WHEN CAST(@clear_backup_failure AS BOOLEAN) THEN NULL ELSE backup_failure_reason END,
  updated_at = @updated_at
WHERE id = @id;

-- name: RecordGitOpsSync :exec
UPDATE gitops_syncs
SET last_sync_at = @last_sync_at, last_sync_status = @last_sync_status, last_sync_error = @last_sync_error, drift = NULL,
  last_sync_commit = COALESCE(sqlc.narg('last_sync_commit'), last_sync_commit),
  synced_files = CASE WHEN CAST(@set_synced_files AS BOOLEAN) THEN sqlc.narg('synced_files') ELSE synced_files END,
  managed_hashes = CASE WHEN CAST(@set_managed_hashes AS BOOLEAN) THEN sqlc.narg('managed_hashes') ELSE managed_hashes END,
  deployed_services = CASE WHEN CAST(@set_deployed_services AS BOOLEAN) THEN sqlc.narg('deployed_services') ELSE deployed_services END,
  updated_at = @updated_at
WHERE id = @id;

-- name: SetGitOpsSyncUnchanged :execrows
UPDATE gitops_syncs SET last_sync_at = @last_sync_at, updated_at = @updated_at
WHERE id = @id AND last_sync_status = 'success' AND last_sync_commit = @last_sync_commit;

-- name: SetGitOpsSyncStatus :exec
UPDATE gitops_syncs SET last_sync_status = @last_sync_status, updated_at = @updated_at WHERE id = @id;

-- name: SetGitOpsSyncCommit :exec
UPDATE gitops_syncs SET last_sync_commit = @last_sync_commit, updated_at = @updated_at WHERE id = @id;

-- name: SetGitOpsPendingRedeploy :exec
UPDATE gitops_syncs SET pending_redeploy = @pending_redeploy, updated_at = @updated_at WHERE id = @id;

-- name: DisableGitOpsAutoSync :exec
UPDATE gitops_syncs SET auto_sync = FALSE, updated_at = @updated_at WHERE id = @id;

-- name: SetGitOpsDrift :exec
UPDATE gitops_syncs SET drift = @drift WHERE id = @id AND updated_at IS NOT DISTINCT FROM sqlc.narg('checked_updated_at');

-- name: RecordGitOpsDeployment :exec
UPDATE gitops_syncs SET deployed_services = @deployed_services, drift = NULL, updated_at = @updated_at
WHERE id = @id AND project_id = @project_id;

-- name: RecordPreDeployRun :exec
UPDATE gitops_syncs
SET pre_deploy_last_run_at = @pre_deploy_last_run_at, pre_deploy_last_run_status = @pre_deploy_last_run_status, pre_deploy_last_run_output = @pre_deploy_last_run_output, updated_at = @updated_at
WHERE id = @id;

-- name: ReplaceGitOpsSyncEnv :execrows
UPDATE gitops_syncs SET env_content = @env_content, updated_at = @updated_at
WHERE id = @id AND env_content = @previous_env_content;

-- name: SetAppliedGitOpsSyncEnv :execrows
UPDATE gitops_syncs SET applied_env_content = env_content, updated_at = @updated_at
WHERE id = @id AND env_content = @env_content;

-- name: MarkGitBackupPending :exec
UPDATE gitops_syncs
SET backup_pending = TRUE, backup_pending_since = CASE WHEN backup_pending_since > @pending_since THEN backup_pending_since ELSE @pending_since END, updated_at = @updated_at
WHERE id = @id;

-- name: SetGitBackupSnapshot :exec
UPDATE gitops_syncs SET last_backup_snapshot = @last_backup_snapshot, updated_at = @updated_at WHERE id = @id;

-- name: RecordGitBackup :exec
UPDATE gitops_syncs
SET last_sync_status = 'success', last_sync_at = @finished_at, last_sync_error = NULL, last_backup_snapshot = @last_backup_snapshot, synced_files = @synced_files,
  backup_conflict = FALSE, backup_failure_reason = NULL,
  last_sync_commit = COALESCE(sqlc.narg('last_sync_commit'), last_sync_commit),
  last_backup_at = CASE WHEN CAST(@committed AS BOOLEAN) THEN @finished_at ELSE COALESCE(last_backup_at, @finished_at) END,
  backup_pending = CASE WHEN backup_pending_since > @started_at THEN backup_pending ELSE FALSE END,
  backup_pending_since = CASE WHEN backup_pending_since > @started_at THEN backup_pending_since END,
  updated_at = @updated_at
WHERE id = @id;

-- name: RecordGitBackupFailure :exec
UPDATE gitops_syncs
SET last_sync_at = @last_sync_at, last_sync_status = @last_sync_status, last_sync_error = @last_sync_error, backup_conflict = @backup_conflict, backup_failure_reason = @backup_failure_reason, updated_at = @updated_at
WHERE id = @id;

-- name: FailInterruptedGitBackups :exec
UPDATE gitops_syncs
SET last_sync_status = 'failed', last_sync_error = 'backup was interrupted by a restart', backup_failure_reason = 'repository', backup_pending = TRUE, backup_pending_since = @pending_since, updated_at = @updated_at
WHERE mode IN ('backup', 'bidirectional') AND last_sync_status = 'running' AND id NOT IN (SELECT key FROM json_each(sqlc.narg('protected_ids')));

-- name: LockGitOpsSyncProjects :exec
SELECT id FROM projects
WHERE gitops_managed_by = CAST(@sync_id AS TEXT) OR projects.id = (SELECT project_id FROM gitops_syncs WHERE gitops_syncs.id = @sync_id)
ORDER BY id
FOR UPDATE;

-- name: DeleteUndeliveredGitOpsSyncs :exec
DELETE FROM gitops_syncs WHERE parent_sync_id = @parent_sync_id AND project_id IS NULL AND last_sync_commit IS NULL;

-- name: DeleteGitOpsSync :exec
DELETE FROM gitops_syncs WHERE id = @id;

-- name: ListOrphanedGitOpsSyncs :many
SELECT id FROM gitops_syncs WHERE environment_id NOT IN (SELECT id FROM environments);

-- name: DeleteGitOpsSyncs :exec
DELETE FROM gitops_syncs WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListGitOpsManagedProjects :many
SELECT * FROM projects WHERE gitops_managed_by = @sync_id;

-- name: SetGitOpsProjectServices :execrows
UPDATE projects SET service_count = @service_count, gitops_managed_by = @sync_id, updated_at = @updated_at
WHERE id = @id AND (gitops_managed_by IS NULL OR gitops_managed_by = '' OR gitops_managed_by = @sync_id);
