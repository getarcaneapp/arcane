-- name: ListAllRemoteDestinations :many
SELECT * FROM s3_destinations;

-- name: ListRemoteDestinationsByName :many
SELECT * FROM s3_destinations ORDER BY name;

-- name: ListRemoteDestinations :many
SELECT * FROM s3_destinations
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR endpoint LIKE sqlc.narg('search') OR bucket LIKE sqlc.narg('search') OR region LIKE sqlc.narg('search') OR prefix LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name WHEN 'type' THEN type WHEN 'endpoint' THEN endpoint WHEN 'bucket' THEN bucket WHEN 'region' THEN region WHEN 'accessKeyId' THEN access_key_id WHEN 'prefix' THEN prefix END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'useSsl' THEN use_ssl WHEN 'forcePathStyle' THEN force_path_style END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name WHEN 'type' THEN type WHEN 'endpoint' THEN endpoint WHEN 'bucket' THEN bucket WHEN 'region' THEN region WHEN 'accessKeyId' THEN access_key_id WHEN 'prefix' THEN prefix END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'useSsl' THEN use_ssl WHEN 'forcePathStyle' THEN force_path_style END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountRemoteDestinations :one
SELECT COUNT(*) FROM s3_destinations
WHERE (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR endpoint LIKE sqlc.narg('search') OR bucket LIKE sqlc.narg('search') OR region LIKE sqlc.narg('search') OR prefix LIKE sqlc.narg('search'));

-- name: GetRemoteDestination :one
SELECT * FROM s3_destinations WHERE id = @id;

-- name: GetRemoteDestinationForUpdate :one
SELECT * FROM s3_destinations WHERE id = @id FOR UPDATE;

-- name: SaveRemoteDestination :exec
INSERT INTO s3_destinations (id, name, endpoint, bucket, region, access_key_id, secret_access_key, prefix, use_ssl, force_path_style, created_at, updated_at, type, host_key)
VALUES (@id, @name, @endpoint, @bucket, @region, @access_key_id, @secret_access_key, @prefix, @use_ssl, @force_path_style, @created_at, @updated_at, @type, @host_key)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, endpoint = excluded.endpoint, bucket = excluded.bucket, region = excluded.region, access_key_id = excluded.access_key_id, secret_access_key = excluded.secret_access_key, prefix = excluded.prefix, use_ssl = excluded.use_ssl, force_path_style = excluded.force_path_style, created_at = excluded.created_at, updated_at = excluded.updated_at, type = excluded.type, host_key = excluded.host_key;

-- name: UpdateRemoteDestination :execrows
UPDATE s3_destinations SET name = @name, endpoint = @endpoint, bucket = @bucket, region = @region, access_key_id = @access_key_id, secret_access_key = @secret_access_key, prefix = @prefix, use_ssl = @use_ssl, force_path_style = @force_path_style, created_at = @created_at, updated_at = @updated_at, type = @type, host_key = @host_key
WHERE id = @id;

-- name: ReleaseRemoteDestinationName :exec
UPDATE s3_destinations SET name = @released_name WHERE name = @name AND id <> @id;

-- name: DeleteRemoteDestination :exec
DELETE FROM s3_destinations WHERE id = @id;

-- name: RemoteDestinationUsedBySystemBackups :one
SELECT CAST(COUNT(*) > 0 AS BOOLEAN) FROM system_backup_runs WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND ((remote_snapshot_id <> '' AND CAST(@retained AS BOOLEAN)) OR status = 'running');

-- name: RemoteDestinationUsedByPoliciesOrResources :one
SELECT CAST((SELECT COUNT(*) FROM volume_backups WHERE s3_destination_id = (SELECT CAST(@destination_id AS TEXT)) AND ((remote_snapshot_id <> '' AND CAST(@retained AS BOOLEAN)) OR status = 'running')) > 0
  OR (SELECT COUNT(*) FROM backup_policies WHERE s3_destination_id = (SELECT CAST(@destination_id AS TEXT)) AND s3_enabled = TRUE) > 0
  OR (SELECT COUNT(*) FROM project_backups WHERE s3_destination_id = (SELECT CAST(@destination_id AS TEXT)) AND ((remote_snapshot_id <> '' AND CAST(@retained AS BOOLEAN)) OR status = 'running')) > 0 AS BOOLEAN);

-- name: DeleteRemoteDestinationStats :exec
DELETE FROM backup_repository_stats WHERE id = CAST(@system_id AS TEXT) OR id LIKE CAST(@volumes_pattern AS TEXT) ESCAPE '\';

-- name: DeleteRemoteOnlySystemBackups :exec
DELETE FROM system_backup_runs WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND remote_snapshot_id <> '' AND COALESCE(local_snapshot_id, '') = '';

-- name: DeleteRemoteOnlyVolumeBackups :exec
DELETE FROM volume_backups WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND remote_snapshot_id <> '' AND COALESCE(local_snapshot_id, '') = '';

-- name: DeleteRemoteOnlyProjectBackups :exec
DELETE FROM project_backups WHERE s3_destination_id = CAST(@destination_id AS TEXT) AND remote_snapshot_id <> '' AND COALESCE(local_snapshot_id, '') = '';

-- name: ClearSystemBackupDestination :exec
UPDATE system_backup_runs SET remote_snapshot_id = '', s3_destination_id = '', destination = 'local' WHERE s3_destination_id = CAST(@destination_id AS TEXT);

-- name: ClearVolumeBackupDestination :exec
UPDATE volume_backups SET remote_snapshot_id = '', s3_destination_id = '', destination = 'local' WHERE s3_destination_id = CAST(@destination_id AS TEXT);

-- name: ClearProjectBackupDestination :exec
UPDATE project_backups SET remote_snapshot_id = '', s3_destination_id = '', destination = 'local' WHERE s3_destination_id = CAST(@destination_id AS TEXT);
