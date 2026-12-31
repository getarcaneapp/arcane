-- name: ListSettings :many
SELECT key, value FROM settings;

-- name: GetSetting :one
SELECT value FROM settings WHERE key = @key;

-- name: SetSetting :exec
INSERT INTO settings (key, value)
VALUES (@key, @value)
ON CONFLICT (key) DO UPDATE SET value = excluded.value;

-- name: SetSettingIfEmpty :one
INSERT INTO settings (key, value)
VALUES (@key, @value)
ON CONFLICT (key) DO UPDATE SET value = CASE WHEN settings.value = '' THEN excluded.value ELSE settings.value END
RETURNING value;

-- name: DeleteUnknownSettings :execrows
DELETE FROM settings WHERE key NOT IN (SELECT key FROM json_each(sqlc.narg('known_keys')));
