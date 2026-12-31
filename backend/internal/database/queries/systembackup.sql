-- name: CreateSystemBackupRun :exec
INSERT INTO system_backup_runs (id, size, created_at, updated_at, status, trigger, destination, local_snapshot_id, remote_snapshot_id, s3_destination_id, policy_id, error)
VALUES (@id, @size, @created_at, @updated_at, @status, @trigger, @destination, @local_snapshot_id, @remote_snapshot_id, @s3_destination_id, @policy_id, @error);

-- name: SaveSystemBackupRun :exec
UPDATE system_backup_runs SET size = @size, status = @status, destination = @destination, local_snapshot_id = @local_snapshot_id, remote_snapshot_id = @remote_snapshot_id, s3_destination_id = @s3_destination_id, error = @error, updated_at = @updated_at
WHERE id = @id AND (status <> 'succeeded' OR CAST(@status AS TEXT) = 'succeeded');

-- name: SaveRestoredSafetyBackup :exec
INSERT INTO system_backup_runs (id, size, created_at, updated_at, status, trigger, destination, local_snapshot_id, remote_snapshot_id, s3_destination_id, policy_id, error)
VALUES (@id, @size, @created_at, @updated_at, 'succeeded', 'safety', 'local', @local_snapshot_id, '', '', '', '')
ON CONFLICT (id) DO UPDATE SET size = excluded.size, status = excluded.status, trigger = excluded.trigger, destination = excluded.destination, local_snapshot_id = excluded.local_snapshot_id, error = excluded.error, updated_at = excluded.updated_at;

-- name: FailSystemBackupRun :exec
UPDATE system_backup_runs SET status = 'failed', error = @error, updated_at = @updated_at WHERE id = @id AND status = 'running';

-- name: FailInterruptedSystemBackupRuns :exec
UPDATE system_backup_runs SET status = 'failed', error = @error, updated_at = @updated_at
WHERE status = 'running' AND id NOT IN (SELECT key FROM json_each(sqlc.narg('protected_ids')));

-- name: DeleteSystemBackupRun :exec
DELETE FROM system_backup_runs WHERE id = @id;

-- name: GetSystemBackupRun :one
SELECT * FROM system_backup_runs WHERE id = @id;

-- name: GetLatestPolicyRun :one
SELECT * FROM system_backup_runs WHERE policy_id = CAST(@policy_id AS TEXT) ORDER BY created_at DESC, id LIMIT 1;

-- name: ListSystemBackupRunsByID :many
SELECT * FROM system_backup_runs WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListRunningSystemBackupRuns :many
SELECT id, size, created_at, local_snapshot_id, remote_snapshot_id, s3_destination_id FROM system_backup_runs WHERE status = 'running';

-- name: CompleteRestoredSystemBackupRun :exec
UPDATE system_backup_runs SET status = 'succeeded', error = '', size = @size, destination = @destination, local_snapshot_id = @local_snapshot_id, remote_snapshot_id = @remote_snapshot_id, s3_destination_id = @s3_destination_id, updated_at = @updated_at
WHERE id = @id;

-- name: ListSystemRunsWithoutPolicy :many
SELECT id FROM system_backup_runs
WHERE status <> 'running' AND trigger NOT IN ('safety', 'manual') AND COALESCE(policy_id, '') <> ''
  AND policy_id NOT IN (SELECT backup_policies.id FROM backup_policies WHERE subject_kind = 'system');

-- name: ListLocalSystemSnapshotIDs :many
SELECT local_snapshot_id FROM system_backup_runs WHERE local_snapshot_id <> '';

-- name: ListRemoteSystemSnapshotIDs :many
SELECT remote_snapshot_id FROM system_backup_runs WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND remote_snapshot_id <> '';

-- name: HasSystemBackupRuns :one
SELECT EXISTS (SELECT 1 FROM system_backup_runs);

-- name: HasLocalSystemSnapshots :one
SELECT EXISTS (SELECT 1 FROM system_backup_runs WHERE local_snapshot_id <> '');

-- name: HasVolumeRepositoryBackups :one
SELECT CAST(EXISTS (SELECT 1 FROM volume_backups WHERE format = 'rustic') OR EXISTS (SELECT 1 FROM project_backups) AS BOOLEAN);

-- name: HasRunningVolumeBackups :one
SELECT CAST(EXISTS (SELECT 1 FROM volume_backups WHERE status = 'running') OR EXISTS (SELECT 1 FROM project_backups WHERE status = 'running') AS BOOLEAN);

-- name: GetLatestManagedVolumeBackup :one
SELECT id, size, created_at, status, trigger, destination, local_snapshot_id, remote_snapshot_id, s3_destination_id, policy_id, error FROM volume_backups
WHERE policy_id LIKE CAST(@pattern AS TEXT)
  AND (CAST(sqlc.narg('policy_from') AS TEXT) IS NULL OR policy_id >= sqlc.narg('policy_from'))
  AND (CAST(sqlc.narg('policy_before') AS TEXT) IS NULL OR policy_id < sqlc.narg('policy_before'))
ORDER BY created_at DESC, id LIMIT 1;

-- name: ListSystemBackupRuns :many
SELECT * FROM system_backup_runs
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR status LIKE sqlc.narg('search') OR trigger LIKE sqlc.narg('search') OR destination LIKE sqlc.narg('search') OR error LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'status' THEN status WHEN 'trigger' THEN trigger WHEN 'destination' THEN destination END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'size' THEN size END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'status' THEN status WHEN 'trigger' THEN trigger WHEN 'destination' THEN destination END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'size' THEN size END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountSystemBackupRuns :one
SELECT COUNT(*) FROM system_backup_runs
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR status LIKE sqlc.narg('search') OR trigger LIKE sqlc.narg('search') OR destination LIKE sqlc.narg('search') OR error LIKE sqlc.narg('search'));

-- name: ListBackupHistory :many
SELECT * FROM (
  SELECT id, size, created_at, status, trigger, destination, '' AS format, local_snapshot_id, remote_snapshot_id, '' AS remote_instance_id, s3_destination_id, policy_id, error, 'system' AS type, 'Arcane' AS resource_name, '' AS resource_id, FALSE AS resource_missing
  FROM system_backup_runs
  UNION ALL
  SELECT id, size, created_at, status, trigger, destination, format, local_snapshot_id, remote_snapshot_id, remote_instance_id, s3_destination_id, policy_id, error, 'volume', volume_name, '', FALSE
  FROM volume_backups
  UNION ALL
  SELECT id, size, created_at, status, trigger, destination, '', local_snapshot_id, remote_snapshot_id, remote_instance_id, s3_destination_id, policy_id, error, 'project', project_name, project_id, NOT EXISTS (SELECT 1 FROM projects WHERE projects.id = project_backups.project_id)
  FROM project_backups
) AS history
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR history.id LIKE sqlc.narg('search') OR history.status LIKE sqlc.narg('search') OR history.trigger LIKE sqlc.narg('search') OR history.destination LIKE sqlc.narg('search') OR history.error LIKE sqlc.narg('search') OR history.resource_name LIKE sqlc.narg('search') OR history.type LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR history.type IN (SELECT key FROM json_each(sqlc.narg('types'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR history.type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR history.status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'id' THEN history.id WHEN 'iD' THEN history.id WHEN 'status' THEN history.status WHEN 'trigger' THEN history.trigger WHEN 'destination' THEN history.destination WHEN 'type' THEN history.type WHEN 'resourceName' THEN history.resource_name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN history.created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'size' THEN history.size END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'id' THEN history.id WHEN 'iD' THEN history.id WHEN 'status' THEN history.status WHEN 'trigger' THEN history.trigger WHEN 'destination' THEN history.destination WHEN 'type' THEN history.type WHEN 'resourceName' THEN history.resource_name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN history.created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'size' THEN history.size END,
  history.id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountBackupHistory :one
SELECT COUNT(*) FROM (
  SELECT id, status, trigger, destination, error, 'system' AS type, 'Arcane' AS resource_name FROM system_backup_runs
  UNION ALL
  SELECT id, status, trigger, destination, error, 'volume', volume_name FROM volume_backups
  UNION ALL
  SELECT id, status, trigger, destination, error, 'project', project_name FROM project_backups
) AS history
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR history.id LIKE sqlc.narg('search') OR history.status LIKE sqlc.narg('search') OR history.trigger LIKE sqlc.narg('search') OR history.destination LIKE sqlc.narg('search') OR history.error LIKE sqlc.narg('search') OR history.resource_name LIKE sqlc.narg('search') OR history.type LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR history.type IN (SELECT key FROM json_each(sqlc.narg('types'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR history.type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR history.status IN (SELECT key FROM json_each(sqlc.narg('statuses'))));
