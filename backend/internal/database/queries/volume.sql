-- name: CreateVolumeBackup :exec
INSERT INTO volume_backups (id, volume_name, size, status, trigger, destination, format, local_snapshot_id, remote_snapshot_id, s3_destination_id, remote_instance_id, policy_id, error, created_at, updated_at)
VALUES (@id, @volume_name, @size, @status, @trigger, @destination, @format, @local_snapshot_id, @remote_snapshot_id, @s3_destination_id, @remote_instance_id, @policy_id, @error, @created_at, @updated_at);

-- name: GetVolumeBackup :one
SELECT * FROM volume_backups WHERE id = @id;

-- name: GetLatestVolumeBackup :one
SELECT * FROM volume_backups WHERE policy_id = @policy_id ORDER BY created_at DESC, id LIMIT 1;

-- name: ListVolumeBackupsByID :many
SELECT * FROM volume_backups WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListVolumeBackups :many
SELECT * FROM volume_backups
WHERE volume_name = @volume_name
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR id LIKE sqlc.narg('search') OR status LIKE sqlc.narg('search') OR trigger LIKE sqlc.narg('search') OR destination LIKE sqlc.narg('search') OR COALESCE(local_snapshot_id, '') LIKE sqlc.narg('search') OR COALESCE(remote_snapshot_id, '') LIKE sqlc.narg('search') OR COALESCE(error, '') LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'id' THEN id WHEN 'status' THEN status WHEN 'trigger' THEN trigger WHEN 'destination' THEN destination WHEN 'remoteSnapshotId' THEN remote_snapshot_id WHEN 'remote_snapshot_id' THEN remote_snapshot_id END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'size' THEN size END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'id' THEN id WHEN 'status' THEN status WHEN 'trigger' THEN trigger WHEN 'destination' THEN destination WHEN 'remoteSnapshotId' THEN remote_snapshot_id WHEN 'remote_snapshot_id' THEN remote_snapshot_id END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'size' THEN size END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountVolumeBackups :one
SELECT COUNT(*) FROM volume_backups
WHERE volume_name = @volume_name
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR id LIKE sqlc.narg('search') OR status LIKE sqlc.narg('search') OR trigger LIKE sqlc.narg('search') OR destination LIKE sqlc.narg('search') OR COALESCE(local_snapshot_id, '') LIKE sqlc.narg('search') OR COALESCE(remote_snapshot_id, '') LIKE sqlc.narg('search') OR COALESCE(error, '') LIKE sqlc.narg('search'));

-- name: ListUnmanagedVolumeBackupCandidates :many
SELECT id, volume_name, CAST(COALESCE(policy_id, '') AS TEXT) AS policy_id, trigger FROM volume_backups
WHERE status <> 'running' AND trigger <> 'safety' AND remote_instance_id = '';

-- name: ListLocalVolumeSnapshotIDs :many
SELECT local_snapshot_id FROM volume_backups WHERE local_snapshot_id <> '';

-- name: ListRemoteVolumeSnapshotIDs :many
SELECT remote_snapshot_id FROM volume_backups WHERE s3_destination_id = @s3_destination_id AND remote_snapshot_id <> '';

-- name: HasLocalVolumeSnapshots :one
SELECT EXISTS (SELECT 1 FROM volume_backups WHERE local_snapshot_id <> '');

-- name: SaveVolumeBackupRun :execrows
UPDATE volume_backups
SET status = @status, error = @error, updated_at = @updated_at,
  size = COALESCE(NULLIF(CAST(@size AS BIGINT), 0), size),
  local_snapshot_id = COALESCE(NULLIF(CAST(@local_snapshot_id AS TEXT), ''), local_snapshot_id),
  remote_snapshot_id = COALESCE(NULLIF(CAST(@remote_snapshot_id AS TEXT), ''), remote_snapshot_id)
WHERE id = @id AND status <> 'succeeded';

-- name: FailRunningVolumeBackup :exec
UPDATE volume_backups SET status = 'failed', error = @error, updated_at = @updated_at WHERE id = @id AND status = 'running';

-- name: FailInterruptedVolumeBackups :exec
UPDATE volume_backups SET status = 'failed', error = 'Backup interrupted by Arcane restart', updated_at = @updated_at
WHERE status = 'running' AND id NOT IN (SELECT key FROM json_each(sqlc.narg('protected')));

-- name: SetVolumeBackupRemoteSnapshot :execrows
UPDATE volume_backups SET remote_snapshot_id = @remote_snapshot_id, s3_destination_id = @s3_destination_id, destination = 'local_s3', updated_at = @updated_at WHERE id = @id;

-- name: ClearVolumeBackupLocalSnapshot :exec
UPDATE volume_backups SET local_snapshot_id = '', destination = 's3', updated_at = @updated_at WHERE id = @id;

-- name: ClearVolumeBackupRemoteSnapshot :exec
UPDATE volume_backups SET remote_snapshot_id = '', s3_destination_id = '', destination = 'local', updated_at = @updated_at WHERE id = @id;

-- name: RenameVolumeBackups :exec
UPDATE volume_backups
SET volume_name = @new_volume_name, updated_at = @updated_at,
  policy_id = CASE WHEN policy_id LIKE CAST(@series AS TEXT) THEN REPLACE(policy_id, CAST(@suffix AS TEXT), CAST(@new_suffix AS TEXT)) ELSE policy_id END
WHERE volume_name = @volume_name;

-- name: DeleteVolumeBackup :exec
DELETE FROM volume_backups WHERE id = @id;
