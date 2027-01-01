-- name: ListImageBuilds :many
SELECT id, environment_id, user_id, username, status, provider, context_dir, dockerfile, target, tags, platforms, build_args, labels, cache_from, cache_to, no_cache, pull, build_network, isolation, shm_size, ulimits, entitlements, privileged, extra_hosts, push, load, digest, error_message, output_truncated, completed_at, duration_ms, created_at
FROM image_builds
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR context_dir LIKE sqlc.narg('search') OR COALESCE(dockerfile, '') LIKE sqlc.narg('search') OR COALESCE(username, '') LIKE sqlc.narg('search') OR COALESCE(provider, '') LIKE sqlc.narg('search') OR COALESCE(error_message, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('providers') AS JSON) IS NULL OR provider IN (SELECT key FROM json_each(sqlc.narg('providers'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'status' THEN status END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'completedAt' THEN completed_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'status' THEN status END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at WHEN 'completedAt' THEN completed_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountImageBuilds :one
SELECT COUNT(*) FROM image_builds
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR context_dir LIKE sqlc.narg('search') OR COALESCE(dockerfile, '') LIKE sqlc.narg('search') OR COALESCE(username, '') LIKE sqlc.narg('search') OR COALESCE(provider, '') LIKE sqlc.narg('search') OR COALESCE(error_message, '') LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('providers') AS JSON) IS NULL OR provider IN (SELECT key FROM json_each(sqlc.narg('providers'))));

-- name: GetImageBuild :one
SELECT * FROM image_builds WHERE id = @id AND environment_id = @environment_id;

-- name: GetImageBuildSource :one
SELECT context_dir, tags FROM image_builds WHERE id = @id AND status = 'success';

-- name: GetImageBuildRequest :one
SELECT environment_id, provider, context_dir, dockerfile, target, tags, platforms, build_args, labels, cache_from, cache_to, no_cache, pull, build_network, isolation, shm_size, ulimits, entitlements, privileged, extra_hosts, push, load
FROM image_builds WHERE id = @id;

-- name: CreateImageBuild :exec
INSERT INTO image_builds (id, environment_id, user_id, username, status, provider, context_dir, dockerfile, target, tags, platforms, build_args, labels, cache_from, cache_to, no_cache, pull, build_network, isolation, shm_size, ulimits, entitlements, privileged, extra_hosts, push, load, created_at, updated_at)
VALUES (@id, @environment_id, @user_id, @username, 'running', @provider, @context_dir, @dockerfile, @target, @tags, @platforms, @build_args, @labels, @cache_from, @cache_to, @no_cache, @pull, @build_network, @isolation, @shm_size, @ulimits, @entitlements, @privileged, @extra_hosts, @push, @load, @created_at, @updated_at);

-- name: CompleteImageBuild :execrows
UPDATE image_builds
SET status = @status, completed_at = @completed_at, duration_ms = @duration_ms, output = @output, output_truncated = @output_truncated, error_message = @error_message, digest = @digest, provider = @provider, updated_at = @updated_at
WHERE id = @id;

-- name: FailRunningImageBuilds :exec
UPDATE image_builds
SET status = 'failed', completed_at = @completed_at, error_message = @error_message, updated_at = @updated_at
WHERE status = 'running';

-- name: DeleteFinishedImageBuildsBefore :execrows
DELETE FROM image_builds
WHERE status IN ('success', 'failed')
  AND COALESCE(completed_at, updated_at, created_at) < @cutoff
  AND id NOT IN (SELECT key FROM json_each(sqlc.narg('protected')));
