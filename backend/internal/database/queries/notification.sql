-- name: ListNotificationSettings :many
SELECT * FROM notification_settings;

-- name: GetNotificationSetting :one
SELECT * FROM notification_settings WHERE provider = @provider;

-- name: GetNotificationConfig :one
SELECT config, CAST(config AS TEXT) AS stored FROM notification_settings WHERE provider = @provider;

-- name: SaveNotificationSetting :one
INSERT INTO notification_settings (provider, enabled, config, created_at, updated_at)
VALUES (@provider, @enabled, @config, @now, @now)
ON CONFLICT (provider) DO UPDATE SET enabled = excluded.enabled, config = excluded.config, updated_at = excluded.updated_at
WHERE CAST(notification_settings.config AS TEXT) = CAST(@previous AS TEXT)
RETURNING *;

-- name: DeleteNotificationSetting :execrows
DELETE FROM notification_settings WHERE provider = @provider;
