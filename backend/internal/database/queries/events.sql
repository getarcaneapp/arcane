-- name: CreateEvent :execrows
INSERT INTO events (id, type, severity, title, description, resource_type, resource_id, resource_name, user_id, username, environment_id, metadata, timestamp, created_at, updated_at, deduplication_key)
VALUES (@id, @type, @severity, @title, @description, @resource_type, @resource_id, @resource_name, @user_id, @username, @environment_id, @metadata, @timestamp, @created_at, @updated_at, @deduplication_key)
ON CONFLICT (deduplication_key) DO NOTHING;

-- name: ListEvents :many
SELECT * FROM events
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR type IN (SELECT key FROM json_each(sqlc.narg('types'))) OR EXISTS (SELECT 1 FROM json_each(sqlc.narg('type_patterns')) WHERE events.type LIKE key))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR title LIKE sqlc.narg('search') OR description LIKE sqlc.narg('search') OR COALESCE(resource_name, '') LIKE sqlc.narg('search') OR COALESCE(username, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('severities') AS JSON) IS NULL OR severity IN (SELECT key FROM json_each(sqlc.narg('severities'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('usernames') AS JSON) IS NULL OR username IN (SELECT key FROM json_each(sqlc.narg('usernames'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'severity' THEN severity WHEN 'type' THEN type WHEN 'title' THEN title WHEN 'username' THEN username WHEN 'resourceType' THEN resource_type WHEN 'resourceId' THEN resource_id WHEN 'resourceName' THEN resource_name WHEN 'userId' THEN user_id END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'timestamp' THEN timestamp WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'severity' THEN severity WHEN 'type' THEN type WHEN 'title' THEN title WHEN 'username' THEN username WHEN 'resourceType' THEN resource_type WHEN 'resourceId' THEN resource_id WHEN 'resourceName' THEN resource_name WHEN 'userId' THEN user_id END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'timestamp' THEN timestamp WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountEvents :one
SELECT COUNT(*) FROM events
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))))
  AND (CAST(sqlc.narg('types') AS JSON) IS NULL OR type IN (SELECT key FROM json_each(sqlc.narg('types'))) OR EXISTS (SELECT 1 FROM json_each(sqlc.narg('type_patterns')) WHERE events.type LIKE key))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR title LIKE sqlc.narg('search') OR description LIKE sqlc.narg('search') OR COALESCE(resource_name, '') LIKE sqlc.narg('search') OR COALESCE(username, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('severities') AS JSON) IS NULL OR severity IN (SELECT key FROM json_each(sqlc.narg('severities'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('usernames') AS JSON) IS NULL OR username IN (SELECT key FROM json_each(sqlc.narg('usernames'))));

-- name: ListRecentEventsByEnvironment :many
SELECT * FROM (
  SELECT * FROM events WHERE environment_id IN (SELECT key FROM json_each(sqlc.narg('environments')))
) AS recent
WHERE (CAST(sqlc.narg('types') AS JSON) IS NULL OR recent.type IN (SELECT key FROM json_each(sqlc.narg('types'))) OR EXISTS (SELECT 1 FROM json_each(sqlc.narg('type_patterns')) WHERE recent.type LIKE key))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR recent.title LIKE sqlc.narg('search') OR recent.description LIKE sqlc.narg('search') OR COALESCE(recent.resource_name, '') LIKE sqlc.narg('search') OR COALESCE(recent.username, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('severities') AS JSON) IS NULL OR recent.severity IN (SELECT key FROM json_each(sqlc.narg('severities'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR recent.resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('usernames') AS JSON) IS NULL OR recent.username IN (SELECT key FROM json_each(sqlc.narg('usernames'))))
ORDER BY recent.timestamp DESC, recent.id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: ListRecentEventsByType :many
SELECT * FROM (
  SELECT * FROM events WHERE type IN (SELECT key FROM json_each(sqlc.narg('types')))
) AS recent
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR recent.environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR recent.title LIKE sqlc.narg('search') OR recent.description LIKE sqlc.narg('search') OR COALESCE(recent.resource_name, '') LIKE sqlc.narg('search') OR COALESCE(recent.username, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('severities') AS JSON) IS NULL OR recent.severity IN (SELECT key FROM json_each(sqlc.narg('severities'))))
  AND (CAST(sqlc.narg('resource_types') AS JSON) IS NULL OR recent.resource_type IN (SELECT key FROM json_each(sqlc.narg('resource_types'))))
  AND (CAST(sqlc.narg('usernames') AS JSON) IS NULL OR recent.username IN (SELECT key FROM json_each(sqlc.narg('usernames'))))
ORDER BY recent.timestamp DESC, recent.id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountEventsBySeverity :many
SELECT severity, COUNT(*) AS count FROM events
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))))
GROUP BY severity;

-- name: DeleteEvent :execrows
DELETE FROM events WHERE id = @id;

-- name: ListEventEnvironments :many
SELECT DISTINCT CAST(COALESCE(environment_id, '0') AS TEXT) FROM events
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))));

-- name: DeleteEvents :exec
DELETE FROM events
WHERE (CAST(sqlc.narg('environments') AS JSON) IS NULL OR environment_id IN (SELECT key FROM json_each(sqlc.narg('environments'))));

-- name: DeleteEventsBefore :execrows
DELETE FROM events WHERE timestamp < @cutoff;
