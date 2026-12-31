-- +goose Up
UPDATE image_updates SET update_type = COALESCE(update_type, ''), used_credential = COALESCE(used_credential, FALSE), notification_sent = COALESCE(notification_sent, FALSE)
WHERE update_type IS NULL OR used_credential IS NULL OR notification_sent IS NULL;
ALTER TABLE image_updates ALTER COLUMN update_type SET NOT NULL, ALTER COLUMN used_credential SET NOT NULL, ALTER COLUMN notification_sent SET NOT NULL;

-- +goose Down
ALTER TABLE image_updates ALTER COLUMN update_type DROP NOT NULL, ALTER COLUMN used_credential DROP NOT NULL, ALTER COLUMN notification_sent DROP NOT NULL;
