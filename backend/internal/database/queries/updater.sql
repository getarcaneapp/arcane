-- name: LockProject :one
SELECT id FROM projects WHERE id = @id FOR UPDATE;

-- name: CreateAutoUpdateRecord :exec
INSERT INTO auto_update_records (id, resource_id, resource_type, resource_name, status, start_time, end_time, update_available, update_applied, old_image_versions, new_image_versions, error, details, created_at, updated_at)
VALUES (@id, @resource_id, @resource_type, @resource_name, @status, @start_time, @end_time, @update_available, @update_applied, @old_image_versions, @new_image_versions, @error, @details, @created_at, @updated_at);

-- name: ListAutoUpdateRecords :many
SELECT * FROM auto_update_records ORDER BY start_time DESC LIMIT CAST(@max_rows AS BIGINT);

-- name: ListContainerUpdatesSince :many
SELECT start_time, resource_name, status, update_applied, new_image_versions, error FROM auto_update_records
WHERE resource_type = 'container' AND start_time >= @since
ORDER BY start_time DESC;

-- name: DeleteAutoUpdateRecordsBefore :execrows
DELETE FROM auto_update_records WHERE start_time < @cutoff;
