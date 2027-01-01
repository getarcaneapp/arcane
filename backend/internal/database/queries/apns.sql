-- name: ListApnsDevices :many
SELECT * FROM apns_devices WHERE user_id = @user_id ORDER BY created_at;

-- name: ListApnsRecipients :many
SELECT apns_devices.user_id, apns_devices.recipient_id, apns_devices.events, apns_devices.environment_ids
FROM apns_devices
JOIN users ON users.id = apns_devices.user_id AND users.disabled = @disabled;

-- name: HasApnsDevices :one
SELECT EXISTS (SELECT 1 FROM apns_devices);

-- name: GetApnsRecipientID :one
SELECT recipient_id FROM apns_devices WHERE id = @id AND user_id = @user_id;

-- name: RegisterApnsDevice :one
INSERT INTO apns_devices (id, user_id, recipient_id, label, events, environment_ids, created_at, updated_at, last_seen_at)
VALUES (@id, @user_id, @recipient_id, @label, @events, @environment_ids, @created_at, @updated_at, @last_seen_at)
ON CONFLICT (recipient_id) DO UPDATE SET label = excluded.label, events = excluded.events, environment_ids = excluded.environment_ids, updated_at = excluded.updated_at, last_seen_at = excluded.last_seen_at
WHERE apns_devices.user_id = excluded.user_id
RETURNING *;

-- name: UpdateApnsDevice :one
UPDATE apns_devices
SET label = COALESCE(CAST(sqlc.narg('label') AS TEXT), label),
  events = COALESCE(sqlc.narg('events'), events),
  environment_ids = COALESCE(sqlc.narg('environment_ids'), environment_ids),
  updated_at = @updated_at,
  last_seen_at = @last_seen_at
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteApnsDevice :execrows
DELETE FROM apns_devices WHERE id = @id AND user_id = @user_id;

-- name: DeleteApnsRecipients :exec
DELETE FROM apns_devices WHERE recipient_id IN (SELECT key FROM json_each(sqlc.narg('recipient_ids')));

-- name: DeleteApnsDevices :exec
DELETE FROM apns_devices;

-- name: CreateApnsOutboxEntry :exec
INSERT INTO apns_outbox (id, event_id, envelope, attempts, next_attempt_at, created_at, updated_at)
VALUES (@id, @event_id, @envelope, 0, @next_attempt_at, @created_at, @updated_at);

-- name: ListDueApnsOutbox :many
SELECT id, envelope, attempts, next_attempt_at FROM apns_outbox WHERE next_attempt_at <= @now ORDER BY next_attempt_at LIMIT @batch_size;

-- name: RescheduleApnsOutboxEntry :exec
UPDATE apns_outbox SET attempts = attempts + 1, next_attempt_at = @next_attempt_at, last_error = @last_error, updated_at = @updated_at WHERE id = @id;

-- name: DeleteApnsOutboxEntry :exec
DELETE FROM apns_outbox WHERE id = @id;

-- name: DeleteApnsOutbox :exec
DELETE FROM apns_outbox;
