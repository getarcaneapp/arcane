-- name: GetImageUpdate :one
SELECT * FROM image_updates WHERE id = @id;

-- name: LockImageUpdates :many
SELECT * FROM image_updates WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids'))) ORDER BY id FOR UPDATE;

-- name: ListImageUpdatesByImage :many
SELECT * FROM image_updates
WHERE (CAST(sqlc.narg('skipped_ids') AS TEXT) IS NULL OR id NOT LIKE sqlc.narg('skipped_ids'))
  AND (id IN (SELECT key FROM json_each(sqlc.narg('image_ids'))) OR image_id IN (SELECT key FROM json_each(sqlc.narg('image_ids'))))
ORDER BY id;

-- name: ListImageUpdatesByContainer :many
SELECT * FROM image_updates WHERE container_id IN (SELECT key FROM json_each(sqlc.narg('container_ids')));

-- name: ListImageUpdatesByRef :many
SELECT * FROM image_updates
WHERE container_id = '' AND project_id = '' AND tag IN (SELECT key FROM json_each(sqlc.narg('tags'))) AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories')))
ORDER BY check_time DESC;

-- name: ListProjectDigestChecks :many
SELECT * FROM image_updates
WHERE project_id <> '' AND update_type = 'digest' AND tag = @tag AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories')))
  AND COALESCE(last_error, '') = '';

-- name: ListUnnotifiedImageUpdates :many
SELECT * FROM image_updates WHERE has_update = TRUE AND notification_sent = FALSE AND project_id = '';

-- name: ListCheckedImageNames :many
SELECT id, repository, tag, check_time, container_id, image_id FROM image_updates WHERE project_id = '';

-- name: ListImagesWithUpdatesOrErrors :many
SELECT id, image_id, has_update, update_type, last_error FROM image_updates WHERE project_id = '' AND (has_update = TRUE OR last_error <> '');

-- name: ListPendingImageUpdates :many
SELECT * FROM image_updates WHERE has_update = TRUE AND project_id = '';

-- name: ListPendingImageRefs :many
SELECT container_id, repository, tag FROM image_updates WHERE has_update = TRUE AND project_id = '';

-- name: ListPendingImageUpdatesByID :many
SELECT * FROM image_updates WHERE has_update = TRUE AND id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: ListProjectImageUpdates :many
SELECT * FROM image_updates WHERE project_id <> '' AND project_id IN (SELECT key FROM json_each(sqlc.narg('project_ids')));

-- name: GetNewerSourceCheck :one
SELECT * FROM image_updates
WHERE (id = @image_id OR image_id = @image_id) AND project_id = '' AND container_id = ''
  AND update_type = 'source' AND tag = @tag AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories'))) AND check_time > @checked_after
ORDER BY check_time DESC
LIMIT 1;

-- name: SetProjectSourceCheck :exec
UPDATE image_updates
SET has_update = FALSE, skipped = FALSE, current_version = @current_version, latest_version = @latest_version, check_time = @check_time,
  last_error = NULL, latest_seen_at = NULL, blocked_reason = NULL, blocked_policy = NULL, updated_at = @updated_at
WHERE id = @id AND policy_key = @policy_key AND check_time = @checked_time;

-- name: ListPendingProjectUpdates :many
SELECT * FROM image_updates WHERE project_id = @project_id AND (has_update = TRUE OR skipped = TRUE);

-- name: ListPendingSourceImages :many
SELECT id, image_id FROM image_updates WHERE (has_update = TRUE OR skipped = TRUE) AND update_type = 'source';

-- name: ListPendingUpdateBlocks :many
SELECT id, latest_digest, latest_version, latest_seen_at, blocked_reason, blocked_policy FROM image_updates WHERE has_update = TRUE;

-- name: HasContainerImageUpdates :one
SELECT EXISTS (SELECT 1 FROM image_updates WHERE container_id <> '');

-- name: HasPendingSourceUpdates :one
SELECT EXISTS (SELECT 1 FROM image_updates WHERE has_update = TRUE AND update_type = 'source' AND project_id = '');

-- name: CreateImageUpdate :execrows
INSERT INTO image_updates (id, repository, tag, has_update, update_type, current_version, latest_version, current_digest, latest_digest, check_time, response_time_ms, last_error, created_at, updated_at, auth_method, auth_username, auth_registry, used_credential, notification_sent, container_id, image_id, project_id, service_name, policy_key, latest_seen_at, current_created, latest_created, blocked_reason, blocked_policy, skipped)
VALUES (@id, @repository, @tag, @has_update, @update_type, @current_version, @latest_version, @current_digest, @latest_digest, @check_time, @response_time_ms, @last_error, @created_at, @updated_at, @auth_method, @auth_username, @auth_registry, @used_credential, @notification_sent, @container_id, @image_id, @project_id, @service_name, @policy_key, @latest_seen_at, @current_created, @latest_created, @blocked_reason, @blocked_policy, @skipped)
ON CONFLICT DO NOTHING;

-- name: SaveImageUpdate :exec
INSERT INTO image_updates (id, repository, tag, has_update, update_type, current_version, latest_version, current_digest, latest_digest, check_time, response_time_ms, last_error, created_at, updated_at, auth_method, auth_username, auth_registry, used_credential, notification_sent, container_id, image_id, project_id, service_name, policy_key, latest_seen_at, current_created, latest_created, blocked_reason, blocked_policy, skipped)
VALUES (@id, @repository, @tag, @has_update, @update_type, @current_version, @latest_version, @current_digest, @latest_digest, @check_time, @response_time_ms, @last_error, @created_at, @updated_at, @auth_method, @auth_username, @auth_registry, @used_credential, @notification_sent, @container_id, @image_id, @project_id, @service_name, @policy_key, @latest_seen_at, @current_created, @latest_created, @blocked_reason, @blocked_policy, @skipped)
ON CONFLICT (id) DO UPDATE SET repository = excluded.repository, tag = excluded.tag, has_update = excluded.has_update, update_type = excluded.update_type, current_version = excluded.current_version, latest_version = excluded.latest_version, current_digest = excluded.current_digest, latest_digest = excluded.latest_digest, check_time = excluded.check_time, response_time_ms = excluded.response_time_ms, last_error = excluded.last_error, updated_at = excluded.updated_at, auth_method = excluded.auth_method, auth_username = excluded.auth_username, auth_registry = excluded.auth_registry, used_credential = excluded.used_credential, notification_sent = excluded.notification_sent, container_id = excluded.container_id, image_id = excluded.image_id, project_id = excluded.project_id, service_name = excluded.service_name, policy_key = excluded.policy_key, latest_seen_at = excluded.latest_seen_at, current_created = excluded.current_created, latest_created = excluded.latest_created, blocked_reason = excluded.blocked_reason, blocked_policy = excluded.blocked_policy, skipped = excluded.skipped;

-- name: SetImageUpdatesNotified :exec
UPDATE image_updates SET notification_sent = TRUE, updated_at = @updated_at
WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')))
  AND id || ' ' || COALESCE(latest_digest, '') || CASE WHEN update_type = 'digest' THEN '' ELSE ' ' || COALESCE(latest_version, '') END IN (SELECT key FROM json_each(sqlc.narg('targets')));

-- name: LockImageUpdateSkips :exec
SELECT pg_advisory_xact_lock(hashtext('image_updates.skipped'));

-- name: ShareImageUpdateSkips :exec
SELECT pg_advisory_xact_lock_shared(hashtext('image_updates.skipped'));

-- name: ListPendingAndSkippedImages :many
SELECT DISTINCT repository, tag, update_type, skipped FROM image_updates WHERE has_update = TRUE OR skipped = TRUE;

-- name: IsImageUpdateSkipped :one
SELECT EXISTS (SELECT 1 FROM skipped_image_updates WHERE image_ref = @image_ref AND target = @target);

-- name: SkipImageUpdate :exec
INSERT INTO skipped_image_updates (image_ref, target) VALUES (@image_ref, @target) ON CONFLICT DO NOTHING;

-- name: UnskipImageUpdate :exec
DELETE FROM skipped_image_updates WHERE image_ref = @image_ref AND target = @target;

-- name: MoveOlderImageUpdates :exec
UPDATE image_updates SET latest_digest = CASE WHEN update_type = 'digest' THEN @target END, latest_version = CASE WHEN update_type <> 'digest' THEN @target END,
  latest_created = NULL, latest_seen_at = NULL, notification_sent = FALSE, blocked_reason = NULL, blocked_policy = NULL
WHERE (has_update = TRUE OR skipped = TRUE) AND update_type IN ('digest', 'source', 'tag') AND CASE WHEN update_type = 'digest' THEN latest_digest ELSE latest_version END <> @target
  AND image_updates.tag = @tag AND image_updates.repository IN (SELECT key FROM json_each(sqlc.narg('repositories')))
  AND EXISTS (SELECT 1 FROM image_updates AS newer WHERE newer.update_type = image_updates.update_type AND (newer.update_type <> 'tag' OR newer.policy_key = image_updates.policy_key)
    AND CASE WHEN newer.update_type = 'digest' THEN newer.latest_digest ELSE newer.latest_version END = @target
    AND newer.tag = @tag AND newer.repository IN (SELECT key FROM json_each(sqlc.narg('repositories'))) AND newer.check_time > image_updates.check_time);

-- name: SetImageUpdatesSkipped :execrows
UPDATE image_updates SET has_update = NOT CAST(@skipped AS BOOLEAN), skipped = CAST(@skipped AS BOOLEAN), updated_at = @updated_at
WHERE (has_update = TRUE OR skipped = TRUE) AND tag = @tag AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories')))
  AND CASE WHEN update_type = 'digest' THEN latest_digest ELSE latest_version END = @target;

-- name: BlockImageUpdates :exec
UPDATE image_updates SET blocked_reason = @blocked_reason, blocked_policy = @blocked_policy, updated_at = @updated_at
WHERE has_update = TRUE AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories')))
  AND CASE WHEN update_type = 'tag' THEN latest_version ELSE tag END = @tag
  AND COALESCE(latest_digest, '') IN ('', @digest);

-- name: ClearPulledImageUpdates :exec
UPDATE image_updates SET has_update = FALSE, skipped = FALSE, latest_seen_at = NULL, blocked_reason = NULL, blocked_policy = NULL, updated_at = @updated_at
WHERE id LIKE 'ref::%' AND tag = @tag AND repository IN (SELECT key FROM json_each(sqlc.narg('repositories')));

-- name: ClearImageUpdate :exec
UPDATE image_updates SET has_update = FALSE, skipped = FALSE, latest_seen_at = NULL, blocked_reason = NULL, blocked_policy = NULL, updated_at = @updated_at
WHERE id = @id AND container_id = @container_id
  AND COALESCE(latest_digest, '') = CAST(@latest_digest AS TEXT) AND COALESCE(latest_version, '') = CAST(@latest_version AS TEXT);

-- name: ClearImageUpdatesByRef :exec
UPDATE image_updates SET has_update = FALSE, skipped = FALSE, latest_seen_at = NULL, blocked_reason = NULL, blocked_policy = NULL, updated_at = @updated_at
WHERE repository = @repository AND tag = @tag AND container_id = ''
  AND COALESCE(latest_digest, '') = CAST(@latest_digest AS TEXT) AND COALESCE(latest_version, '') = CAST(@latest_version AS TEXT);

-- name: SetProjectCheckPulled :exec
UPDATE image_updates
SET has_update = FALSE, skipped = FALSE, latest_seen_at = NULL, blocked_reason = NULL, blocked_policy = NULL, current_version = @version, latest_version = @version,
  current_digest = @digest, latest_digest = @digest, current_created = @created, latest_created = @created, check_time = @check_time, updated_at = @updated_at
WHERE id = @id AND check_time = @checked_time;

-- name: DeleteImageUpdate :exec
DELETE FROM image_updates WHERE id = @id;

-- name: DeleteCheckedImageName :execrows
DELETE FROM image_updates WHERE id = @id AND check_time = @check_time;

-- name: DeleteImageUpdateByRef :exec
DELETE FROM image_updates WHERE id = @id AND repository || ':' || tag = @ref;

-- name: DeleteImageUpdatesByImage :exec
DELETE FROM image_updates
WHERE id IN (SELECT key FROM json_each(sqlc.narg('image_ids'))) OR image_id IN (SELECT key FROM json_each(sqlc.narg('image_ids')));

-- name: DeleteImageUpdatesByContainer :exec
DELETE FROM image_updates WHERE container_id IN (SELECT key FROM json_each(sqlc.narg('container_ids')));

-- name: DeleteProjectImageUpdates :exec
DELETE FROM image_updates WHERE project_id = @project_id;

-- name: ListPatchedImageRefs :many
SELECT DISTINCT patched_ref FROM image_patches WHERE status = 'completed';
