-- name: GetCustomImage :one
SELECT * FROM custom_images WHERE slot = @slot AND size = @size;

-- name: CreateCustomImage :exec
INSERT INTO custom_images (id, slot, size, data, mime_type, created_at, updated_at)
VALUES (@id, @slot, @size, @data, @mime_type, @created_at, @updated_at);

-- name: DeleteCustomImages :exec
DELETE FROM custom_images WHERE slot = @slot;
