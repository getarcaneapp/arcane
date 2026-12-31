-- name: GetUpgradeJob :one
SELECT * FROM environment_update_jobs WHERE id = @id;

-- name: LockUpgradeJob :one
SELECT * FROM environment_update_jobs WHERE id = @id FOR UPDATE;

-- name: GetLatestUpgradeJob :one
SELECT * FROM environment_update_jobs ORDER BY created_at DESC LIMIT 1;

-- name: GetActiveUpgradeJob :one
SELECT * FROM environment_update_jobs WHERE status IN ('pending_restart', 'running') ORDER BY created_at DESC LIMIT 1;

-- name: CreateUpgradeJob :exec
INSERT INTO environment_update_jobs (id, created_at, updated_at, status, user_id, username, manager_version_at_start, manager_digest_at_start, manager_target_version, results, error, completed_at)
VALUES (@id, @created_at, @updated_at, @status, @user_id, @username, @manager_version_at_start, @manager_digest_at_start, @manager_target_version, @results, @error, @completed_at);

-- name: SaveUpgradeJob :exec
UPDATE environment_update_jobs SET updated_at = @updated_at, status = @status, results = @results, error = @error, completed_at = @completed_at
WHERE id = @id;
