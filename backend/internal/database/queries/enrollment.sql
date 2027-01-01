-- name: ListEnrollmentTokens :many
SELECT enrollment_tokens.id, enrollment_tokens.name, enrollment_tokens.environment_id, environments.name AS environment_name, enrollment_tokens.max_uses, enrollment_tokens.use_count, enrollment_tokens.created_at, enrollment_tokens.last_used_at
FROM enrollment_tokens
LEFT JOIN environments ON environments.id = enrollment_tokens.environment_id
ORDER BY enrollment_tokens.created_at, enrollment_tokens.id;

-- name: GetEnrollmentToken :one
SELECT * FROM enrollment_tokens WHERE id = @id;

-- name: GetEnrollmentTokenByHash :one
SELECT * FROM enrollment_tokens WHERE token_hash = @token_hash;

-- name: SaveEnrollmentToken :exec
INSERT INTO enrollment_tokens (id, name, token_hash, token_encrypted, environment_id, max_uses, use_count, last_used_at, created_at, updated_at)
VALUES (@id, @name, @token_hash, @token_encrypted, @environment_id, @max_uses, 0, NULL, @created_at, @updated_at)
ON CONFLICT (environment_id) WHERE environment_id IS NOT NULL DO UPDATE
SET id = excluded.id, name = excluded.name, token_hash = excluded.token_hash, token_encrypted = excluded.token_encrypted, max_uses = excluded.max_uses, use_count = excluded.use_count, last_used_at = excluded.last_used_at, created_at = excluded.created_at, updated_at = excluded.updated_at;

-- name: ConsumeEnrollmentToken :execrows
UPDATE enrollment_tokens SET use_count = use_count + 1, last_used_at = @now, updated_at = @now
WHERE id = @id AND (max_uses IS NULL OR use_count < max_uses);

-- name: RefundEnrollmentToken :exec
UPDATE enrollment_tokens SET use_count = use_count - 1, updated_at = @updated_at
WHERE id = @id AND use_count > 0;

-- name: DeleteEnrollmentToken :one
DELETE FROM enrollment_tokens WHERE id = @id RETURNING *;
