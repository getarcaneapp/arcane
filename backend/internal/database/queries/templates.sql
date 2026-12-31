-- name: ListComposeTemplates :many
SELECT id, name, description, is_custom, is_remote, registry_id, meta_version, meta_author, meta_tags, meta_remote_url, meta_env_url, meta_documentation_url, meta_icon_url, meta_registry_icon_url
FROM compose_templates;

-- name: ListFolderTemplates :many
SELECT * FROM compose_templates
WHERE is_remote = FALSE AND registry_id IS NULL
ORDER BY id;

-- name: ListDownloadedTemplates :many
SELECT * FROM compose_templates
WHERE is_remote = FALSE AND registry_id IS NULL AND description LIKE @description AND meta_remote_url = @remote_url
ORDER BY created_at;

-- name: ListTemplatesByFolder :many
SELECT * FROM compose_templates
WHERE is_remote = FALSE AND registry_id IS NULL AND (description = @description OR name = @name);

-- name: GetComposeTemplate :one
SELECT * FROM compose_templates WHERE id = @id;

-- name: SaveComposeTemplate :exec
INSERT INTO compose_templates (id, name, description, content, env_content, is_custom, is_remote, registry_id, meta_version, meta_author, meta_tags, meta_remote_url, meta_env_url, meta_documentation_url, meta_icon_url, created_at, updated_at, meta_registry_icon_url)
VALUES (@id, @name, @description, @content, @env_content, @is_custom, @is_remote, @registry_id, @meta_version, @meta_author, @meta_tags, @meta_remote_url, @meta_env_url, @meta_documentation_url, @meta_icon_url, @created_at, @updated_at, @meta_registry_icon_url)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, description = excluded.description, content = excluded.content, env_content = excluded.env_content, is_custom = excluded.is_custom, meta_version = excluded.meta_version, meta_author = excluded.meta_author, meta_tags = excluded.meta_tags, meta_remote_url = excluded.meta_remote_url, meta_env_url = excluded.meta_env_url, meta_documentation_url = excluded.meta_documentation_url, meta_icon_url = excluded.meta_icon_url, updated_at = excluded.updated_at, meta_registry_icon_url = excluded.meta_registry_icon_url;

-- name: DeleteComposeTemplate :exec
DELETE FROM compose_templates WHERE id = @id;

-- name: ListTemplateRegistries :many
SELECT * FROM template_registries;

-- name: ListTemplateRegistriesByID :many
SELECT * FROM template_registries WHERE id IN (SELECT key FROM json_each(sqlc.narg('ids')));

-- name: GetTemplateRegistry :one
SELECT * FROM template_registries WHERE id = @id;

-- name: CreateTemplateRegistry :exec
INSERT INTO template_registries (id, name, url, enabled, description, created_at, updated_at)
VALUES (@id, @name, @url, @enabled, @description, @created_at, @updated_at);

-- name: UpdateTemplateRegistry :execrows
UPDATE template_registries
SET name = @name, url = @url, enabled = @enabled, description = @description, updated_at = @updated_at
WHERE id = @id AND name = @previous_name AND url = @previous_url AND enabled = @previous_enabled AND COALESCE(description, '') = COALESCE(@previous_description, '');

-- name: DeleteTemplateRegistry :execrows
DELETE FROM template_registries WHERE id = @id;
