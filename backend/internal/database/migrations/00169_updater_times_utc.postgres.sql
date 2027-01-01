-- +goose Up
UPDATE environment_update_jobs SET user_id = COALESCE(user_id, ''), username = COALESCE(username, ''), manager_version_at_start = COALESCE(manager_version_at_start, ''), manager_digest_at_start = COALESCE(manager_digest_at_start, ''), manager_target_version = COALESCE(manager_target_version, '')
WHERE user_id IS NULL OR username IS NULL OR manager_version_at_start IS NULL OR manager_digest_at_start IS NULL OR manager_target_version IS NULL;
ALTER TABLE environment_update_jobs ALTER COLUMN user_id SET NOT NULL, ALTER COLUMN username SET NOT NULL, ALTER COLUMN manager_version_at_start SET NOT NULL, ALTER COLUMN manager_digest_at_start SET NOT NULL, ALTER COLUMN manager_target_version SET NOT NULL;
UPDATE environment_update_jobs SET status = 'failed', error = 'replaced by a newer upgrade job', completed_at = CURRENT_TIMESTAMP
WHERE status IN ('running', 'pending_restart') AND id <> (SELECT id FROM environment_update_jobs WHERE status IN ('running', 'pending_restart') ORDER BY created_at DESC, id DESC LIMIT 1);
CREATE UNIQUE INDEX idx_environment_update_jobs_active ON environment_update_jobs ((status IN ('running', 'pending_restart'))) WHERE status IN ('running', 'pending_restart');

-- +goose Down
DROP INDEX idx_environment_update_jobs_active;
ALTER TABLE environment_update_jobs ALTER COLUMN user_id DROP NOT NULL, ALTER COLUMN username DROP NOT NULL, ALTER COLUMN manager_version_at_start DROP NOT NULL, ALTER COLUMN manager_digest_at_start DROP NOT NULL, ALTER COLUMN manager_target_version DROP NOT NULL;
