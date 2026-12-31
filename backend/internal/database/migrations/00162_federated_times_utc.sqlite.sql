-- +goose Up
UPDATE federated_token_replays SET expires_at = strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at)
WHERE datetime(expires_at) IS NOT NULL;

UPDATE federated_credentials SET
  created_at = COALESCE(strftime('%Y-%m-%d %H:%M:%f+00:00', created_at), created_at),
  updated_at = COALESCE(strftime('%Y-%m-%d %H:%M:%f+00:00', updated_at), updated_at),
  last_used_at = COALESCE(strftime('%Y-%m-%d %H:%M:%f+00:00', last_used_at), last_used_at),
  expires_at = COALESCE(strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at), expires_at);

-- +goose Down
UPDATE federated_token_replays SET expires_at = strftime('%Y-%m-%d %H:%M:%f+00:00', expires_at, '+14 hours')
WHERE datetime(expires_at) IS NOT NULL;
