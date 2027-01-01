-- +goose Up
UPDATE api_keys SET expires_at = strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at)
WHERE datetime(expires_at) IS NOT NULL;
