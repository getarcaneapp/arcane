-- name: CreateProjectBackup :exec
INSERT INTO project_backups (id, project_id, project_name, compose_name, status, trigger, destination, local_snapshot_id, remote_snapshot_id, s3_destination_id, size, volumes, stopped_containers, files, remote_instance_id, error, created_at, updated_at, completed_at, policy_id, orphaned_at)
VALUES (@id, @project_id, @project_name, @compose_name, @status, @trigger, @destination, @local_snapshot_id, @remote_snapshot_id, @s3_destination_id, @size, @volumes, @stopped_containers, @files, @remote_instance_id, @error, @created_at, @updated_at, @completed_at, @policy_id, @orphaned_at);

-- name: GetProjectBackup :one
SELECT * FROM project_backups WHERE id = @id;

-- name: ListProjectBackupsByID :many
SELECT * FROM project_backups WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListProjectBackups :many
SELECT * FROM project_backups WHERE project_id = @project_id
ORDER BY created_at DESC, id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountProjectBackups :one
SELECT COUNT(*) FROM project_backups WHERE project_id = @project_id;

-- name: GetLatestProjectBackup :one
SELECT * FROM project_backups WHERE policy_id = @policy_id ORDER BY created_at DESC, id LIMIT 1;

-- name: GetLatestGlobalProjectBackup :one
SELECT * FROM project_backups
WHERE policy_id LIKE CAST(@pattern AS TEXT)
  AND (CAST(sqlc.narg('first_series') AS TEXT) IS NULL OR policy_id >= sqlc.narg('first_series'))
  AND (CAST(sqlc.narg('after_series') AS TEXT) IS NULL OR policy_id < sqlc.narg('after_series'))
ORDER BY created_at DESC, id
LIMIT 1;

-- name: ListScheduledProjectBackups :many
SELECT id, policy_id FROM project_backups WHERE status <> 'running' AND trigger = 'scheduled' AND policy_id <> '' AND remote_instance_id = '';

-- name: SaveProjectBackupSnapshots :exec
UPDATE project_backups SET
  local_snapshot_id = COALESCE(NULLIF(CAST(@local_snapshot_id AS TEXT), ''), local_snapshot_id),
  remote_snapshot_id = COALESCE(NULLIF(CAST(@remote_snapshot_id AS TEXT), ''), remote_snapshot_id),
  size = @size, stopped_containers = @stopped_containers, updated_at = @updated_at
WHERE id = @id AND status <> 'succeeded';

-- name: CompleteProjectBackup :exec
UPDATE project_backups SET
  local_snapshot_id = COALESCE(NULLIF(CAST(@local_snapshot_id AS TEXT), ''), local_snapshot_id),
  remote_snapshot_id = COALESCE(NULLIF(CAST(@remote_snapshot_id AS TEXT), ''), remote_snapshot_id),
  status = @status, destination = @destination, error = @error, size = @size, stopped_containers = @stopped_containers, completed_at = @completed_at, updated_at = @updated_at
WHERE id = @id AND status <> 'succeeded';

-- name: FailProjectBackup :exec
UPDATE project_backups SET status = 'failed', error = @error, completed_at = @completed_at, updated_at = @updated_at WHERE id = @id AND status = 'running';

-- name: FailInterruptedProjectBackups :exec
UPDATE project_backups SET status = 'failed', error = @error, updated_at = @updated_at
WHERE status = 'running' AND id NOT IN (SELECT key FROM json_each(sqlc.narg('protected')));

-- name: AddFoundProjectBackupCopies :execrows
UPDATE project_backups SET
  status = 'succeeded', destination = @destination,
  local_snapshot_id = COALESCE(sqlc.narg('found_local_snapshot_id'), local_snapshot_id),
  remote_snapshot_id = COALESCE(sqlc.narg('found_remote_snapshot_id'), remote_snapshot_id),
  s3_destination_id = COALESCE(sqlc.narg('s3_destination_id'), s3_destination_id),
  remote_instance_id = COALESCE(sqlc.narg('remote_instance_id'), remote_instance_id),
  error = COALESCE(sqlc.narg('error'), error), size = COALESCE(sqlc.narg('size'), size), updated_at = @updated_at
WHERE id = @id AND status = @status AND local_snapshot_id = @local_snapshot_id AND remote_snapshot_id = @remote_snapshot_id;

-- name: KeepProjectBackupSnapshots :exec
UPDATE project_backups SET local_snapshot_id = @local_snapshot_id, remote_snapshot_id = @remote_snapshot_id, s3_destination_id = @s3_destination_id, destination = @destination, updated_at = @updated_at WHERE id = @id;

-- name: DeleteProjectBackups :exec
DELETE FROM project_backups WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));
