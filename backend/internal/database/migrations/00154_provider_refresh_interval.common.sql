-- +goose Up
ALTER TABLE providers ADD COLUMN refresh_interval TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE providers DROP COLUMN refresh_interval;
