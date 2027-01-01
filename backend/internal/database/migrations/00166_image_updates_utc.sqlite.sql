-- +goose Up
UPDATE image_updates SET update_type = COALESCE(update_type, ''), used_credential = COALESCE(used_credential, FALSE), notification_sent = COALESCE(notification_sent, FALSE)
WHERE update_type IS NULL OR used_credential IS NULL OR notification_sent IS NULL;
UPDATE image_updates SET check_time = rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', check_time), '0'), '.') || '+00:00'
WHERE datetime(check_time) IS NOT NULL;
