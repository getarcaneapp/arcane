-- name: GetKVEntry :one
SELECT * FROM kv WHERE key = @key;

-- name: GetKVEntryForUpdate :one
SELECT * FROM kv WHERE key = @key FOR UPDATE;

-- name: ListKVEntriesByPattern :many
SELECT * FROM kv WHERE key LIKE CAST(@pattern AS TEXT) ESCAPE '\';

-- name: SetKVEntry :exec
INSERT INTO kv (key, value, created_at, updated_at)
VALUES (@key, @value, @now, @now)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;

-- name: CreateKVEntryIfAbsent :execrows
INSERT INTO kv (key, value, created_at, updated_at)
VALUES (@key, @value, @now, @now)
ON CONFLICT DO NOTHING;

-- name: CompareAndSwapKVEntry :execrows
UPDATE kv SET value = @next, updated_at = @now
WHERE key = @key AND value = @previous;

-- name: DeleteKVEntry :exec
DELETE FROM kv WHERE key = @key;
