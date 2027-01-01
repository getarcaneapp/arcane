-- +goose Up
UPDATE apns_outbox SET next_attempt_at = strftime('%Y-%m-%d %H:%M:%f+00:00', next_attempt_at)
WHERE datetime(next_attempt_at) IS NOT NULL;

-- +goose Down
UPDATE apns_outbox SET next_attempt_at = strftime('%Y-%m-%d %H:%M:%f+00:00', next_attempt_at, '-12 hours')
WHERE datetime(next_attempt_at) IS NOT NULL;
