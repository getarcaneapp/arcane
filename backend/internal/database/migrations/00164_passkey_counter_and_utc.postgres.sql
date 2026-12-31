-- +goose Up
ALTER TABLE passkeys ALTER COLUMN sign_count TYPE bigint;

-- +goose Down
ALTER TABLE passkeys ALTER COLUMN sign_count TYPE integer USING LEAST(sign_count, 2147483647);
