-- +goose Up
DELETE FROM notification_settings WHERE id NOT IN (SELECT MIN(id) FROM notification_settings GROUP BY provider);
DROP INDEX IF EXISTS idx_notification_settings_provider;
CREATE UNIQUE INDEX idx_notification_settings_provider ON notification_settings(provider);

-- +goose Down
DROP INDEX IF EXISTS idx_notification_settings_provider;
CREATE INDEX idx_notification_settings_provider ON notification_settings(provider);
