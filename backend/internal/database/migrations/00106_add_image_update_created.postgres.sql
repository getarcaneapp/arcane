-- +goose Up
ALTER TABLE image_updates ADD COLUMN IF NOT EXISTS current_created timestamp with time zone;
ALTER TABLE image_updates ADD COLUMN IF NOT EXISTS latest_created timestamp with time zone;

-- +goose Down
ALTER TABLE image_updates DROP COLUMN IF EXISTS latest_created;
ALTER TABLE image_updates DROP COLUMN IF EXISTS current_created;
