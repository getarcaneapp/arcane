-- name: ListBackupPolicies :many
SELECT * FROM backup_policies WHERE subject_kind = @subject_kind AND subject_id = @subject_id ORDER BY created_at, id;

-- name: LockBackupPolicies :many
SELECT id, updated_at FROM backup_policies WHERE subject_kind = @subject_kind AND subject_id = @subject_id ORDER BY created_at, id FOR UPDATE;

-- name: ListEnabledBackupPolicies :many
SELECT * FROM backup_policies WHERE subject_kind = @subject_kind AND enabled = TRUE;

-- name: ListBackupPolicyIDs :many
SELECT id FROM backup_policies WHERE subject_kind = @subject_kind;

-- name: ListBackupPolicySubjects :many
SELECT DISTINCT subject_id FROM backup_policies WHERE subject_kind = @subject_kind AND subject_id <> '';

-- name: GetBackupPolicy :one
SELECT * FROM backup_policies WHERE id = @id AND subject_kind = @subject_kind AND subject_id = @subject_id;

-- name: GetEnabledBackupPolicy :one
SELECT * FROM backup_policies WHERE id = @id AND enabled = TRUE;

-- name: GetBackupPolicySchedule :one
SELECT schedule FROM backup_policies WHERE id = @id;

-- name: HasEnabledBackupPolicy :one
SELECT EXISTS (SELECT 1 FROM backup_policies WHERE subject_kind = @subject_kind AND subject_id = @subject_id AND enabled = TRUE);

-- name: LockBackupPolicySubject :exec
SELECT pg_advisory_xact_lock(hashtext('backup_policies.subject'), hashtext(@subject));

-- name: SaveBackupPolicy :exec
INSERT INTO backup_policies (id, subject_kind, subject_id, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled, s3_destination_id, options, created_at, updated_at)
VALUES (@id, @subject_kind, @subject_id, @enabled, @schedule, @retention_count, @stop_containers, @local_enabled, @s3_enabled, @s3_destination_id, @options, @created_at, @updated_at)
ON CONFLICT (id) DO UPDATE SET subject_kind = excluded.subject_kind, subject_id = excluded.subject_id, enabled = excluded.enabled, schedule = excluded.schedule, retention_count = excluded.retention_count, stop_containers = excluded.stop_containers, local_enabled = excluded.local_enabled, s3_enabled = excluded.s3_enabled, s3_destination_id = excluded.s3_destination_id, options = excluded.options, updated_at = excluded.updated_at;

-- name: RenameBackupPolicySubject :exec
UPDATE backup_policies SET subject_id = @new_subject_id, updated_at = @updated_at WHERE subject_kind = @subject_kind AND subject_id = @subject_id;

-- name: DisableBackupPolicyRemote :execrows
UPDATE backup_policies SET s3_enabled = NOT local_enabled, enabled = local_enabled, updated_at = @updated_at
WHERE id = @id AND s3_destination_id = @s3_destination_id AND enabled = TRUE AND s3_enabled = TRUE AND local_enabled = @local_enabled;

-- name: DeleteBackupPolicies :exec
DELETE FROM backup_policies WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: DeleteSubjectBackupPolicies :many
DELETE FROM backup_policies WHERE subject_kind = @subject_kind AND subject_id = @subject_id RETURNING id;

-- name: HasRecoveryKey :one
SELECT EXISTS (SELECT 1 FROM system_backup_recovery_config WHERE id = @id AND encrypted_recovery_key <> '');

-- name: GetEncryptedRecoveryKey :one
SELECT encrypted_recovery_key FROM system_backup_recovery_config WHERE id = @id AND encrypted_recovery_key <> '';

-- name: SaveEncryptedRecoveryKey :exec
INSERT INTO system_backup_recovery_config (id, encrypted_recovery_key, created_at, updated_at)
VALUES (@id, @encrypted_recovery_key, @created_at, @updated_at)
ON CONFLICT (id) DO UPDATE SET encrypted_recovery_key = excluded.encrypted_recovery_key, updated_at = excluded.updated_at;

-- name: DeleteRecoveryKey :exec
DELETE FROM system_backup_recovery_config WHERE id = @id;

-- name: ListBackupRepositoryStats :many
SELECT * FROM backup_repository_stats ORDER BY id;

-- name: SaveBackupRepositoryStats :exec
INSERT INTO backup_repository_stats (id, snapshot_count, stored_bytes, raw_bytes, logical_bytes, created_at, updated_at)
VALUES (@id, @snapshot_count, @stored_bytes, @raw_bytes, @logical_bytes, @created_at, @updated_at)
ON CONFLICT (id) DO UPDATE SET snapshot_count = excluded.snapshot_count, stored_bytes = excluded.stored_bytes, raw_bytes = excluded.raw_bytes, logical_bytes = excluded.logical_bytes, updated_at = excluded.updated_at;

-- name: DeleteBackupRepositoryStats :exec
DELETE FROM backup_repository_stats WHERE id = @id;

-- name: HasRemoteSystemSnapshots :one
SELECT CAST(COUNT(*) > 0 AS BOOLEAN) FROM system_backup_runs WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND COALESCE(remote_snapshot_id, '') <> '';

-- name: HasRemoteVolumeSnapshots :one
SELECT CAST((SELECT COUNT(*) FROM volume_backups WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND COALESCE(remote_snapshot_id, '') <> '' AND COALESCE(remote_instance_id, '') = '') > 0
  OR (SELECT COUNT(*) FROM project_backups WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND COALESCE(remote_snapshot_id, '') <> '' AND COALESCE(remote_instance_id, '') = '') > 0 AS BOOLEAN);

-- name: ListPolicyRuns :many
WITH runs AS (
  SELECT 'system_backup_runs' AS source, id, status, policy_id, local_snapshot_id, remote_snapshot_id, created_at FROM system_backup_runs
  UNION ALL
  SELECT 'volume_backups', id, status, policy_id, local_snapshot_id, remote_snapshot_id, created_at FROM volume_backups
  UNION ALL
  SELECT 'project_backups', id, status, policy_id, local_snapshot_id, remote_snapshot_id, created_at FROM project_backups
)
SELECT id, status, CAST(COALESCE(remote_snapshot_id, '') <> '' AS BOOLEAN) AS offsite FROM runs
WHERE source = CAST(@source AS TEXT) AND policy_id = CAST(@policy_id AS TEXT) AND (COALESCE(local_snapshot_id, '') <> '' OR COALESCE(remote_snapshot_id, '') <> '')
ORDER BY runs.created_at DESC, runs.id;

-- name: ListExpiredUnmanagedRuns :many
WITH expired AS (
  SELECT id FROM system_backup_runs
  WHERE CAST(@source AS TEXT) = 'system_backup_runs' AND status <> 'running'
    AND ((trigger IN ('safety', 'manager') AND system_backup_runs.created_at < @cutoff) OR system_backup_runs.orphaned_at < @cutoff)
  UNION ALL
  SELECT id FROM volume_backups
  WHERE CAST(@source AS TEXT) = 'volume_backups' AND status <> 'running'
    AND ((trigger IN ('safety', 'manager') AND volume_backups.created_at < @cutoff) OR volume_backups.orphaned_at < @cutoff)
  UNION ALL
  SELECT id FROM project_backups
  WHERE CAST(@source AS TEXT) = 'project_backups' AND status <> 'running'
    AND ((trigger IN ('safety', 'manager') AND project_backups.created_at < @cutoff) OR project_backups.orphaned_at < @cutoff)
)
SELECT id FROM expired
WHERE (CAST(sqlc.narg('within') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('within'))))
ORDER BY RANDOM()
LIMIT 500;

-- name: ListOrphanedRuns :many
SELECT id FROM system_backup_runs WHERE CAST(@source AS TEXT) = 'system_backup_runs' AND orphaned_at IS NOT NULL
UNION ALL
SELECT id FROM volume_backups WHERE CAST(@source AS TEXT) = 'volume_backups' AND orphaned_at IS NOT NULL
UNION ALL
SELECT id FROM project_backups WHERE CAST(@source AS TEXT) = 'project_backups' AND orphaned_at IS NOT NULL;

-- name: SetOrphanedSystemRuns :exec
UPDATE system_backup_runs SET orphaned_at = @orphaned_at WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: SetOrphanedVolumeBackups :exec
UPDATE volume_backups SET orphaned_at = @orphaned_at WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: SetOrphanedProjectBackups :exec
UPDATE project_backups SET orphaned_at = @orphaned_at WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));
