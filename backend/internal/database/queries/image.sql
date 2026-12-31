-- name: CreateImagePatch :execrows
INSERT INTO image_patches (id, environment_id, original_image_id, original_ref, original_digest, patched_ref, mode, status, activity_id, created_at, updated_at)
VALUES (@id, @environment_id, @original_image_id, @original_ref, @original_digest, @patched_ref, @mode, 'patching', @activity_id, @created_at, @created_at)
ON CONFLICT (id) DO NOTHING;

-- name: GetImagePatch :one
SELECT * FROM image_patches WHERE id = @id;

-- name: GetImagePatchForUpdate :one
SELECT * FROM image_patches WHERE id = @id FOR UPDATE;

-- name: RetryImagePatch :execrows
UPDATE image_patches SET status = 'patching', error = NULL, patched_image_id = '', activity_id = @activity_id, updated_at = @updated_at
WHERE id = @id AND status = 'failed' AND COALESCE(error, '') <> @interrupted_error;

-- name: SetImagePatchOutput :exec
UPDATE image_patches SET patched_image_id = @patched_image_id WHERE id = @id;

-- name: FinishImagePatch :exec
UPDATE image_patches SET status = @status, error = @error, packages_updated = @packages_updated, duration_ms = @duration_ms, updated_at = @updated_at
WHERE id = @id AND status <> 'completed';

-- name: FailInterruptedImagePatches :exec
UPDATE image_patches SET status = 'failed', error = @error, updated_at = @updated_at WHERE status = 'patching';

-- name: DeleteImagePatchesBefore :execrows
DELETE FROM image_patches
WHERE image_patches.status IN ('completed', 'failed') AND COALESCE(image_patches.updated_at, image_patches.created_at) < @cutoff
  AND EXISTS (SELECT 1 FROM image_patches AS newer WHERE newer.environment_id = image_patches.environment_id
    AND newer.original_image_id = image_patches.original_image_id
    AND (newer.created_at > image_patches.created_at OR (newer.created_at = image_patches.created_at AND newer.id < image_patches.id)))
  AND (image_patches.status <> 'completed' OR (EXISTS (SELECT 1 FROM image_patches AS newer WHERE newer.environment_id = image_patches.environment_id
    AND newer.patched_ref = image_patches.patched_ref AND newer.status = 'completed'
    AND (newer.created_at > image_patches.created_at OR (newer.created_at = image_patches.created_at AND newer.id < image_patches.id)))
    AND EXISTS (SELECT 1 FROM image_patches AS newer WHERE newer.environment_id = image_patches.environment_id
    AND newer.original_image_id = image_patches.original_image_id AND newer.status = 'completed'
    AND (newer.created_at > image_patches.created_at OR (newer.created_at = image_patches.created_at AND newer.id < image_patches.id)))));

-- name: ListImagePatches :many
SELECT * FROM image_patches
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR original_ref LIKE sqlc.narg('search') OR patched_ref LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'status' THEN status END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'status' THEN status END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountImagePatches :one
SELECT COUNT(*) FROM image_patches
WHERE environment_id = @environment_id
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR original_ref LIKE sqlc.narg('search') OR patched_ref LIKE sqlc.narg('search'))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))));

-- name: ListCompletedPatchRefs :many
SELECT DISTINCT patched_ref FROM image_patches WHERE environment_id = @environment_id AND status = 'completed';

-- name: ListLatestPatchesByRef :many
SELECT * FROM image_patches
WHERE id IN (
  SELECT ranked.id FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY patched_ref ORDER BY created_at DESC, id DESC) AS position
    FROM image_patches
    WHERE image_patches.environment_id = @environment_id AND image_patches.status = 'completed'
  ) AS ranked
  WHERE ranked.position = 1
)
ORDER BY created_at DESC, id DESC;

-- name: ListLatestPatchesByImage :many
SELECT * FROM image_patches
WHERE id IN (
  SELECT ranked.id FROM (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY original_image_id ORDER BY created_at DESC, id) AS position
    FROM image_patches
    WHERE image_patches.environment_id = @environment_id AND image_patches.original_image_id IN (SELECT key FROM json_each(sqlc.narg('image_ids')))
  ) AS ranked
  WHERE ranked.position = 1
);

-- name: ListPatchTargets :many
SELECT id, image_name, fixable_count, total_count, scan_time FROM (
  SELECT id, image_name, status, fixable_count, total_count, scan_time, created_at, ROW_NUMBER() OVER (PARTITION BY image_name ORDER BY scan_time DESC, id DESC) AS position FROM vulnerability_scans
) AS scans
WHERE scans.position = 1 AND status = 'completed' AND id IN (SELECT image_id FROM vulnerability_reports)
  AND image_name NOT LIKE 'sha256:%' AND image_name NOT LIKE '%<none>%' AND image_name <> id
  AND image_name NOT LIKE '%:arcane-stage-%' AND image_name NOT LIKE 'arcane-rollback:%' AND image_name NOT LIKE '%:arcane-rollback-%'
  AND (fixable_count > 0 OR id IN (SELECT original_image_id FROM image_patches WHERE environment_id = @environment_id))
  AND (CAST(sqlc.narg('excluded_names') AS JSON) IS NULL OR image_name NOT IN (SELECT excluded.key FROM json_each(sqlc.narg('excluded_names')) AS excluded))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR image_name LIKE sqlc.narg('search'))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'scanTime' THEN scan_time WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'imageName' THEN image_name END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'fixableCount' THEN fixable_count END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'scanTime' THEN scan_time WHEN 'createdAt' THEN created_at END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'imageName' THEN image_name END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'fixableCount' THEN fixable_count END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountPatchTargets :one
SELECT COUNT(*) FROM (
  SELECT id, image_name, status, fixable_count, scan_time, ROW_NUMBER() OVER (PARTITION BY image_name ORDER BY scan_time DESC, id DESC) AS position FROM vulnerability_scans
) AS scans
WHERE scans.position = 1 AND status = 'completed' AND id IN (SELECT image_id FROM vulnerability_reports)
  AND image_name NOT LIKE 'sha256:%' AND image_name NOT LIKE '%<none>%' AND image_name <> id
  AND image_name NOT LIKE '%:arcane-stage-%' AND image_name NOT LIKE 'arcane-rollback:%' AND image_name NOT LIKE '%:arcane-rollback-%'
  AND (fixable_count > 0 OR id IN (SELECT original_image_id FROM image_patches WHERE environment_id = @environment_id))
  AND (CAST(sqlc.narg('excluded_names') AS JSON) IS NULL OR image_name NOT IN (SELECT excluded.key FROM json_each(sqlc.narg('excluded_names')) AS excluded))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR image_name LIKE sqlc.narg('search'));

-- name: ListScansToPatch :many
SELECT id, image_name FROM (
  SELECT id, image_name, status, fixable_count, scan_time, ROW_NUMBER() OVER (PARTITION BY image_name ORDER BY scan_time DESC, id DESC) AS position FROM vulnerability_scans
) AS scans
WHERE scans.position = 1 AND status = 'completed' AND id IN (SELECT image_id FROM vulnerability_reports)
  AND image_name NOT LIKE 'sha256:%' AND image_name NOT LIKE '%<none>%' AND image_name <> id
  AND image_name NOT LIKE '%:arcane-stage-%' AND image_name NOT LIKE 'arcane-rollback:%' AND image_name NOT LIKE '%:arcane-rollback-%'
  AND fixable_count > 0
  AND NOT EXISTS (
    SELECT 1 FROM image_patches
    WHERE environment_id = @environment_id AND original_image_id = scans.id
      AND image_patches.status IN ('completed', 'patching') AND image_patches.created_at >= scans.scan_time
  )
ORDER BY image_name;

-- name: ListScansByImageName :many
SELECT image_name, status, fixable_count, total_count, scan_time FROM vulnerability_scans
WHERE image_name IN (SELECT key FROM json_each(sqlc.narg('image_names')))
ORDER BY scan_time DESC;

-- name: RenameStagedScan :exec
UPDATE vulnerability_scans SET image_name = @image_name WHERE id = @id AND image_name LIKE '%:arcane-stage-%';

-- name: ListProjectNames :many
SELECT id, name FROM projects;
