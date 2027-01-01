-- +goose Up
ALTER TABLE image_updates ADD COLUMN current_created DATETIME;
ALTER TABLE image_updates ADD COLUMN latest_created DATETIME;

-- +goose Down
ALTER TABLE image_updates DROP COLUMN latest_created;
ALTER TABLE image_updates DROP COLUMN current_created;
