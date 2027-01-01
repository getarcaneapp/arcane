-- name: CreateActivity :execrows
INSERT INTO activities (id, created_at, updated_at, environment_id, type, status, resource_type, resource_id, resource_name, progress, step, latest_message, started_by_user_id, started_by_username, started_by_display_name, started_at, ended_at, duration_ms, error, metadata, batch_id)
VALUES (@id, @created_at, @updated_at, @environment_id, @type, @status, @resource_type, @resource_id, @resource_name, @progress, @step, @latest_message, @started_by_user_id, @started_by_username, @started_by_display_name, @started_at, @ended_at, @duration_ms, @error, @metadata, @batch_id)
ON CONFLICT (id) DO NOTHING;

-- name: GetActivity :one
SELECT * FROM activities WHERE id = @id;

-- name: GetActivityForUpdate :one
SELECT * FROM activities WHERE id = @id FOR UPDATE;

-- name: GetEnvironmentActivity :one
SELECT * FROM activities WHERE id = @id AND environment_id = @environment_id;

-- name: ListActivityStatuses :many
SELECT id, status FROM activities WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListActivities :many
SELECT * FROM activities
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('hidden_type') AS TEXT) IS NULL OR type <> sqlc.narg('hidden_type'))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR type LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(resource_name, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(latest_message, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(error, '') LIKE sqlc.narg('search') ESCAPE '\')
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR type IN (SELECT key FROM json_each(sqlc.narg('types'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'environmentId' THEN environment_id WHEN 'environmentID' THEN environment_id WHEN 'type' THEN type WHEN 'status' THEN status WHEN 'resourceType' THEN resource_type WHEN 'resourceName' THEN resource_name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'startedAt' THEN started_at WHEN 'endedAt' THEN ended_at WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'durationMs' THEN duration_ms END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'environmentId' THEN environment_id WHEN 'environmentID' THEN environment_id WHEN 'type' THEN type WHEN 'status' THEN status WHEN 'resourceType' THEN resource_type WHEN 'resourceName' THEN resource_name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'startedAt' THEN started_at WHEN 'endedAt' THEN ended_at WHEN 'createdAt' THEN created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'durationMs' THEN duration_ms END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: ListRecentActivities :many
SELECT * FROM activities
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('hidden_type') AS TEXT) IS NULL OR type <> sqlc.narg('hidden_type'))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR type LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(resource_name, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(latest_message, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(error, '') LIKE sqlc.narg('search') ESCAPE '\')
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR type IN (SELECT key FROM json_each(sqlc.narg('types'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
ORDER BY CASE WHEN status IN ('queued', 'running') THEN 0 ELSE 1 END, COALESCE(ended_at, created_at) DESC, id DESC
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountActivities :one
SELECT COUNT(*) FROM activities
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('hidden_type') AS TEXT) IS NULL OR type <> sqlc.narg('hidden_type'))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR type LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(resource_name, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(latest_message, '') LIKE sqlc.narg('search') ESCAPE '\' OR COALESCE(error, '') LIKE sqlc.narg('search') ESCAPE '\')
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR type IN (SELECT key FROM json_each(sqlc.narg('types'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))));

-- name: ListUnfinishedActivities :many
SELECT id, started_at, metadata FROM activities
WHERE status IN ('queued', 'running')
  AND (CAST(sqlc.narg('status') AS TEXT) IS NULL OR status = sqlc.narg('status'))
  AND (CAST(sqlc.narg('type') AS TEXT) IS NULL OR type = sqlc.narg('type'))
  AND (CAST(sqlc.narg('excluded_type') AS TEXT) IS NULL OR type <> sqlc.narg('excluded_type'))
  AND (CAST(sqlc.narg('started_before') AS TIMESTAMPTZ) IS NULL OR started_at < sqlc.narg('started_before'))
  AND id NOT IN (SELECT key FROM json_each(sqlc.narg('excluded_ids')))
ORDER BY started_at
LIMIT CAST(@page_size AS BIGINT);

-- name: ListRunningActivities :many
SELECT id, started_at, metadata FROM activities WHERE status = 'running' ORDER BY id;

-- name: FinishRestoredActivity :exec
UPDATE activities
SET status = @status,
  progress = COALESCE(sqlc.narg('progress'), progress),
  step = COALESCE(sqlc.narg('step'), step),
  latest_message = @latest_message,
  error = @error,
  ended_at = @ended_at,
  duration_ms = @duration_ms,
  updated_at = @ended_at
WHERE id = @id;

-- name: UpdateActivity :one
UPDATE activities
SET status = COALESCE(sqlc.narg('status'), status),
  resource_name = COALESCE(sqlc.narg('resource_name'), resource_name),
  progress = COALESCE(sqlc.narg('progress'), progress),
  step = COALESCE(sqlc.narg('step'), step),
  latest_message = COALESCE(sqlc.narg('latest_message'), latest_message),
  error = COALESCE(sqlc.narg('error'), error),
  metadata = COALESCE(sqlc.narg('metadata'), metadata),
  ended_at = COALESCE(sqlc.narg('ended_at'), ended_at),
  duration_ms = COALESCE(sqlc.narg('duration_ms'), duration_ms),
  updated_at = @updated_at
WHERE id = @id AND (status IN ('queued', 'running') OR NOT CAST(@only_unfinished AS BOOLEAN))
RETURNING *;

-- name: SetActivityMetadata :exec
UPDATE activities SET metadata = @metadata, updated_at = @updated_at WHERE id = @id;

-- name: UpdateActivityOutput :one
UPDATE activities
SET latest_message = @latest_message,
  progress = COALESCE(sqlc.narg('progress'), progress),
  step = COALESCE(sqlc.narg('step'), step),
  updated_at = @updated_at
WHERE id = @id AND status IN ('queued', 'running')
RETURNING *;

-- name: SaveJobActivity :execrows
INSERT INTO activities (id, created_at, updated_at, environment_id, type, status, resource_type, resource_id, resource_name, progress, step, latest_message, started_by_user_id, started_by_username, started_by_display_name, started_at, ended_at, duration_ms, error, metadata, batch_id)
VALUES (@id, @created_at, @updated_at, @environment_id, @type, @status, @resource_type, @resource_id, @resource_name, @progress, @step, @latest_message, @started_by_user_id, @started_by_username, @started_by_display_name, @started_at, @ended_at, @duration_ms, @error, @metadata, @batch_id)
ON CONFLICT (id) DO UPDATE SET updated_at = excluded.updated_at, environment_id = excluded.environment_id, status = excluded.status, step = excluded.step, latest_message = excluded.latest_message, ended_at = excluded.ended_at, duration_ms = excluded.duration_ms, error = excluded.error, metadata = excluded.metadata
WHERE activities.type = 'job_run';

-- name: FailAbandonedActivities :many
UPDATE activities
SET status = 'failed', latest_message = @message, error = @message, ended_at = @ended_at, updated_at = @ended_at, duration_ms = CAST(CAST(durations.value AS TEXT) AS BIGINT)
FROM json_each(@durations) AS durations
WHERE activities.id = durations.key AND activities.status IN ('queued', 'running')
RETURNING activities.*;

-- name: DeleteActivityHistory :execrows
DELETE FROM activities
WHERE environment_id = @environment_id AND status IN ('success', 'failed', 'cancelled')
  AND (CAST(sqlc.narg('hidden_type') AS TEXT) IS NULL OR type <> sqlc.narg('hidden_type'));

-- name: DeleteActivitiesBefore :execrows
DELETE FROM activities
WHERE status IN ('success', 'failed', 'cancelled') AND COALESCE(ended_at, updated_at, created_at) < @cutoff;

-- name: DeleteExcessActivities :execrows
DELETE FROM activities
WHERE status IN ('success', 'failed', 'cancelled') AND id IN (
  SELECT ranked.id FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY environment_id ORDER BY COALESCE(ended_at, updated_at, created_at) DESC, started_at DESC) AS activity_rank
    FROM activities
    WHERE status IN ('success', 'failed', 'cancelled')
  ) AS ranked
  WHERE ranked.activity_rank > CAST(@max_entries AS BIGINT)
);

-- name: CreateActivityMessage :exec
INSERT INTO activity_messages (id, created_at, updated_at, activity_id, level, message, payload)
VALUES (@id, @created_at, @updated_at, @activity_id, @level, @message, @payload);

-- name: ListActivityMessages :many
SELECT * FROM activity_messages WHERE activity_id = @activity_id ORDER BY created_at DESC LIMIT CAST(@page_size AS BIGINT);
