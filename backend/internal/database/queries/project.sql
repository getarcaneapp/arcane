-- name: ListProjects :many
SELECT * FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
  AND (CAST(sqlc.narg('archived') AS BOOLEAN) IS NULL OR is_archived = sqlc.narg('archived'))
  AND (CAST(sqlc.narg('tags') AS JSON) IS NULL OR EXISTS (SELECT 1 FROM project_tags WHERE project_tags.project_id = projects.id AND project_tags.name IN (SELECT key FROM json_each(sqlc.narg('tags')))))
  AND (CAST(sqlc.narg('names') AS JSON) IS NULL OR name IN (SELECT key FROM json_each(sqlc.narg('names'))))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR path LIKE sqlc.narg('search') OR status LIKE sqlc.narg('search') OR COALESCE(dir_name, '') LIKE sqlc.narg('search')
    OR EXISTS (SELECT 1 FROM project_tags WHERE project_tags.project_id = projects.id AND LOWER(project_tags.name) LIKE sqlc.narg('tag_search')))
ORDER BY CASE CAST(@sort_desc AS TEXT) WHEN 'name' THEN name WHEN 'path' THEN path WHEN 'status' THEN status END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'serviceCount' THEN service_count WHEN 'service_count' THEN service_count WHEN 'runningCount' THEN running_count WHEN 'running_count' THEN running_count END DESC,
  CASE CAST(@sort_desc AS TEXT) WHEN 'createdAt' THEN created_at END DESC,
  CASE CAST(@sort_asc AS TEXT) WHEN 'name' THEN name WHEN 'path' THEN path WHEN 'status' THEN status END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'serviceCount' THEN service_count WHEN 'service_count' THEN service_count WHEN 'runningCount' THEN running_count WHEN 'running_count' THEN running_count END,
  CASE CAST(@sort_asc AS TEXT) WHEN 'createdAt' THEN created_at END,
  id
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountProjects :one
SELECT COUNT(*) FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
  AND (CAST(sqlc.narg('archived') AS BOOLEAN) IS NULL OR is_archived = sqlc.narg('archived'))
  AND (CAST(sqlc.narg('tags') AS JSON) IS NULL OR EXISTS (SELECT 1 FROM project_tags WHERE project_tags.project_id = projects.id AND project_tags.name IN (SELECT key FROM json_each(sqlc.narg('tags')))))
  AND (CAST(sqlc.narg('names') AS JSON) IS NULL OR name IN (SELECT key FROM json_each(sqlc.narg('names'))))
  AND (CAST(sqlc.narg('statuses') AS JSON) IS NULL OR status IN (SELECT key FROM json_each(sqlc.narg('statuses'))))
  AND (CAST(sqlc.narg('search') AS TEXT) IS NULL OR name LIKE sqlc.narg('search') OR path LIKE sqlc.narg('search') OR status LIKE sqlc.narg('search') OR COALESCE(dir_name, '') LIKE sqlc.narg('search')
    OR EXISTS (SELECT 1 FROM project_tags WHERE project_tags.project_id = projects.id AND LOWER(project_tags.name) LIKE sqlc.narg('tag_search')));

-- name: ListAllProjects :many
SELECT * FROM projects WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))));

-- name: ListProjectFolders :many
SELECT id, name, path, gitops_managed_by FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
  AND (CAST(sqlc.narg('names') AS JSON) IS NULL OR name IN (SELECT key FROM json_each(sqlc.narg('names'))))
ORDER BY id;

-- name: ListInterruptedProjects :many
SELECT * FROM projects WHERE status IN ('deploying', 'restarting');

-- name: ListProjectsWithoutBuildRefs :many
SELECT * FROM projects WHERE build_image_refs_json IS NULL;

-- name: ListProjectIdentities :many
SELECT id, name, dir_name, path, status, compose_project_name, gitops_managed_by FROM projects;

-- name: ListProjectNames :many
SELECT id, name FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
ORDER BY id;

-- name: ListProjectReferences :many
SELECT id, name FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
ORDER BY name;

-- name: ListProjectImageRefs :many
SELECT image_refs_json FROM projects
WHERE image_refs_json <> '' AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))));

-- name: ListProjectBuildImageRefs :many
SELECT CAST(build_image_refs_json AS TEXT) AS build_image_refs_json FROM projects WHERE build_image_refs_json <> '';

-- name: GetProject :one
SELECT * FROM projects WHERE id = @id;

-- name: GetProjectForUpdate :one
SELECT * FROM projects WHERE id = @id FOR UPDATE;

-- name: LockProject :one
SELECT id FROM projects WHERE id = @id FOR UPDATE;

-- name: GetProjectByPath :one
SELECT * FROM projects WHERE path = @path;

-- name: GetProjectByName :one
SELECT * FROM projects WHERE name = @name OR name = @normalized_name ORDER BY id LIMIT 1;

-- name: CountProjectsInDirectory :one
SELECT COUNT(*) FROM projects WHERE path = @path OR path LIKE CAST(@nested_pattern AS TEXT) ESCAPE '\';

-- name: CountProjectNameDuplicates :one
SELECT COUNT(*) FROM projects WHERE name = @name AND path <> @path AND id <> @id;

-- name: CreateProject :exec
INSERT INTO projects (id, name, dir_name, path, status, service_count, running_count, created_at, updated_at, status_reason, gitops_managed_by, compose_project_name, is_archived, archived_at, image_refs_json, build_image_refs_json)
VALUES (@id, @name, @dir_name, @path, @status, @service_count, @running_count, @created_at, @updated_at, @status_reason, @gitops_managed_by, @compose_project_name, @is_archived, @archived_at, @image_refs_json, @build_image_refs_json);

-- name: UpdateDiscoveredProject :execrows
UPDATE projects
SET name = @name, dir_name = @dir_name, compose_project_name = @compose_project_name, service_count = COALESCE(CAST(sqlc.narg('service_count') AS BIGINT), service_count), updated_at = @updated_at
WHERE id = @id AND path = @path AND name = @previous_name AND compose_project_name IS NOT DISTINCT FROM sqlc.narg('previous_compose_project_name');

-- name: SetProjectComposeName :exec
UPDATE projects SET name = @name, compose_project_name = @compose_project_name, updated_at = @updated_at WHERE id = @id;

-- name: RenameProject :exec
UPDATE projects
SET name = @name, dir_name = @dir_name, path = @path, status = @status, status_reason = @status_reason, service_count = @service_count, running_count = @running_count, updated_at = @updated_at
WHERE id = @id;

-- name: RestoreProjectName :exec
UPDATE projects SET name = @name, dir_name = @dir_name, path = @path, updated_at = @updated_at WHERE id = @id;

-- name: SetProjectUpdated :exec
UPDATE projects SET updated_at = @updated_at WHERE id = @id;

-- name: SetProjectArchived :exec
UPDATE projects SET is_archived = @is_archived, archived_at = @archived_at, updated_at = @updated_at WHERE id = @id;

-- name: SetProjectStatus :exec
UPDATE projects SET status = @status, updated_at = @updated_at WHERE id = @id;

-- name: SetProjectRuntime :exec
UPDATE projects
SET status = COALESCE(sqlc.narg('status'), status), service_count = @service_count, running_count = @running_count, updated_at = @updated_at
WHERE id = @id;

-- name: ReconcileProjectStatus :exec
UPDATE projects SET status = @status WHERE id = @id AND status = @previous_status;

-- name: SetInferredServiceCounts :exec
UPDATE projects
SET service_count = CAST(CAST(counts.value AS TEXT) AS INTEGER), updated_at = @updated_at
FROM json_each(@counts) AS counts
WHERE projects.id = counts.key AND projects.service_count = 0;

-- name: SetProjectImageRefs :exec
UPDATE projects
SET image_refs_json = @image_refs_json, build_image_refs_json = COALESCE(sqlc.narg('build_image_refs_json'), build_image_refs_json), updated_at = @updated_at
WHERE id = @id;

-- name: DeleteProjectGitBackups :exec
DELETE FROM gitops_syncs WHERE mode IN ('backup', 'bidirectional') AND project_id = @project_id;

-- name: DeleteProject :exec
DELETE FROM projects WHERE id = @id;

-- name: LinkProjectToGitOps :execrows
UPDATE projects SET gitops_managed_by = @sync_id, updated_at = @updated_at
WHERE id = @id AND (gitops_managed_by IS NULL OR gitops_managed_by = '' OR gitops_managed_by = @sync_id);

-- name: SetGitOpsSyncProject :execrows
UPDATE gitops_syncs SET project_id = @project_id, updated_at = @updated_at WHERE id = @id;

-- name: UnlinkGitOpsSyncProject :exec
UPDATE gitops_syncs SET project_id = NULL, updated_at = @updated_at WHERE id = @id AND project_id = @project_id;

-- name: ListProjectTags :many
SELECT * FROM project_tags WHERE project_id IN (SELECT key FROM json_each(sqlc.narg('project_ids')))
ORDER BY project_id, name, source, color;

-- name: ListProjectTagOptions :many
SELECT name, color FROM project_tags
WHERE (CAST(sqlc.narg('project_ids') AS JSON) IS NULL OR project_id IN (SELECT key FROM json_each(sqlc.narg('project_ids'))))
ORDER BY name, source DESC, color;

-- name: CountProjectTags :one
SELECT COUNT(*) FROM project_tags
WHERE project_id = @project_id AND source = @source AND (CAST(sqlc.narg('name') AS TEXT) IS NULL OR name = sqlc.narg('name'));

-- name: GetProjectTagColor :one
SELECT color FROM project_tags WHERE name = @name ORDER BY source DESC, color LIMIT 1;

-- name: CreateProjectTag :exec
INSERT INTO project_tags (project_id, name, source, color)
VALUES (@project_id, @name, @source, @color)
ON CONFLICT DO NOTHING;

-- name: DeleteProjectTags :exec
DELETE FROM project_tags
WHERE project_id = @project_id AND source = @source AND (CAST(sqlc.narg('name') AS TEXT) IS NULL OR name = sqlc.narg('name'));

-- name: ListProjectRevisions :many
SELECT id, created_at, created_by, source FROM project_revisions
WHERE project_id = @project_id
ORDER BY created_at DESC, id DESC
LIMIT CAST(@page_size AS BIGINT) OFFSET CAST(@page_start AS BIGINT);

-- name: CountProjectRevisions :one
SELECT COUNT(*) FROM project_revisions WHERE project_id = @project_id;

-- name: GetProjectRevision :one
SELECT * FROM project_revisions WHERE project_id = @project_id AND id = @id;

-- name: CreateProjectRevision :exec
INSERT INTO project_revisions (id, created_at, updated_at, project_id, content, content_hash, created_by, source)
VALUES (@id, @created_at, @updated_at, @project_id, @content, @content_hash, @created_by, @source);

-- name: DeleteProjectRevision :exec
DELETE FROM project_revisions WHERE project_id = @project_id AND id = @id;

-- name: PruneProjectRevisions :exec
DELETE FROM project_revisions
WHERE project_revisions.project_id = @project_id
  AND project_revisions.id NOT IN (SELECT kept.id FROM project_revisions AS kept WHERE kept.project_id = @project_id ORDER BY kept.created_at DESC, kept.id DESC LIMIT CAST(@keep AS BIGINT));
