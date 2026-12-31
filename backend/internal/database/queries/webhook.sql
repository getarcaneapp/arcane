-- name: ListWebhooks :many
SELECT * FROM webhooks WHERE environment_id = @environment_id ORDER BY created_at DESC;

-- name: ListWebhookTokenHashes :many
SELECT token_hash FROM webhooks;

-- name: GetWebhook :one
SELECT * FROM webhooks WHERE id = @id AND environment_id = @environment_id;

-- name: GetWebhookByTokenHash :one
SELECT * FROM webhooks WHERE token_hash = @token_hash;

-- name: CountProjectWebhooks :one
SELECT COUNT(*) FROM webhooks WHERE target_type = 'project' AND environment_id = @environment_id AND target_id = @target_id;

-- name: CreateWebhook :exec
INSERT INTO webhooks (id, name, token_hash, token_prefix, target_type, action_type, target_id, target_ref, environment_id, enabled, last_triggered_at, created_at, updated_at, targets, user_id, api_key_id)
VALUES (@id, @name, @token_hash, @token_prefix, @target_type, @action_type, @target_id, @target_ref, @environment_id, @enabled, @last_triggered_at, @created_at, @updated_at, @targets, @user_id, @api_key_id);

-- name: UpdateWebhook :execrows
UPDATE webhooks
SET enabled = @enabled, targets = @targets, target_id = @target_id, user_id = @user_id, api_key_id = @api_key_id, updated_at = @updated_at
WHERE id = @id AND environment_id = @environment_id
  AND enabled = @checked_enabled AND targets = @checked_targets AND target_id = @checked_target_id
  AND user_id = @checked_user_id AND api_key_id = @checked_api_key_id;

-- name: SetWebhookTriggered :exec
UPDATE webhooks SET last_triggered_at = @last_triggered_at, updated_at = @updated_at WHERE id = @id;

-- name: SetWebhookContainer :exec
UPDATE webhooks SET target_id = @target_id, target_ref = @target_ref, updated_at = @updated_at
WHERE id = @id AND target_id = @checked_target_id AND target_ref = @checked_target_ref;

-- name: RetargetProjectWebhooks :execrows
UPDATE webhooks
SET environment_id = @target_environment_id, target_id = @target_project_id, updated_at = @updated_at
WHERE target_type = 'project' AND environment_id = @source_environment_id AND target_id = @source_project_id;

-- name: DeleteWebhook :one
DELETE FROM webhooks WHERE id = @id AND environment_id = @environment_id RETURNING name, token_hash;

-- name: ListWebhookProjects :many
SELECT id, name FROM projects
WHERE (CAST(sqlc.narg('ids') AS JSON) IS NULL OR id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
ORDER BY id;

-- name: ListWebhookSyncs :many
SELECT gitops_syncs.id, gitops_syncs.name, gitops_syncs.repository_id, gitops_syncs.branch, gitops_syncs.mode, gitops_syncs.auto_sync, gitops_syncs.project_id, gitops_syncs.parent_sync_id, git_repositories.enabled AS repository_enabled
FROM gitops_syncs LEFT JOIN git_repositories ON git_repositories.id = gitops_syncs.repository_id AND CAST(@with_repository AS BOOLEAN)
WHERE gitops_syncs.environment_id = @environment_id
  AND (CAST(sqlc.narg('ids') AS JSON) IS NULL OR gitops_syncs.id IN (SELECT key FROM json_each(sqlc.narg('ids'))))
ORDER BY gitops_syncs.id;

-- name: WebhookRepositoryExists :one
SELECT EXISTS (SELECT 1 FROM git_repositories WHERE id = @id);
