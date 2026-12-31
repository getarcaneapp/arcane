-- +goose Up
UPDATE environment_update_jobs SET user_id = COALESCE(user_id, ''), username = COALESCE(username, ''), manager_version_at_start = COALESCE(manager_version_at_start, ''), manager_digest_at_start = COALESCE(manager_digest_at_start, ''), manager_target_version = COALESCE(manager_target_version, '')
WHERE user_id IS NULL OR username IS NULL OR manager_version_at_start IS NULL OR manager_digest_at_start IS NULL OR manager_target_version IS NULL;
UPDATE auto_update_records SET start_time = strftime('%Y-%m-%d %H:%M:%S', substr(start_time, 1, 19) || substr(start_time, -6)) || substr(start_time, 20, length(start_time) - 25) || '+00:00'
WHERE start_time GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND start_time NOT LIKE '%+00:00' AND datetime(start_time) IS NOT NULL;
UPDATE auto_update_records SET end_time = strftime('%Y-%m-%d %H:%M:%S', substr(end_time, 1, 19) || substr(end_time, -6)) || substr(end_time, 20, length(end_time) - 25) || '+00:00'
WHERE end_time GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND end_time NOT LIKE '%+00:00' AND datetime(end_time) IS NOT NULL;
UPDATE auto_update_records SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE auto_update_records SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE environment_update_jobs SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE environment_update_jobs SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE environment_update_jobs SET completed_at = strftime('%Y-%m-%d %H:%M:%S', substr(completed_at, 1, 19) || substr(completed_at, -6)) || substr(completed_at, 20, length(completed_at) - 25) || '+00:00'
WHERE completed_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND completed_at NOT LIKE '%+00:00' AND datetime(completed_at) IS NOT NULL;
UPDATE environment_update_jobs SET status = 'failed', error = 'replaced by a newer upgrade job', completed_at = strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')
WHERE status IN ('running', 'pending_restart') AND id <> (SELECT id FROM environment_update_jobs WHERE status IN ('running', 'pending_restart') ORDER BY created_at DESC, id DESC LIMIT 1);
CREATE UNIQUE INDEX idx_environment_update_jobs_active ON environment_update_jobs ((status IN ('running', 'pending_restart'))) WHERE status IN ('running', 'pending_restart');

-- +goose Down
DROP INDEX idx_environment_update_jobs_active;
