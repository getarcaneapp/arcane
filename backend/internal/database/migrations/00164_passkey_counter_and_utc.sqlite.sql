-- +goose Up
UPDATE totp_credentials SET updated_at = strftime('%Y-%m-%d %H:%M:%f+00:00', updated_at)
WHERE datetime(updated_at) IS NOT NULL;
UPDATE passkey_ceremonies SET expires_at = strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at)
WHERE datetime(expires_at) IS NOT NULL;
UPDATE auth_transactions SET expires_at = strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at)
WHERE datetime(expires_at) IS NOT NULL;

-- +goose Down
UPDATE totp_credentials SET updated_at = strftime('%Y-%m-%d %H:%M:%f+00:00', updated_at, '-12 hours')
WHERE datetime(updated_at) IS NOT NULL;
DELETE FROM passkey_ceremonies;
DELETE FROM auth_transactions;
