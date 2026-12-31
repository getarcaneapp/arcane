-- +goose Up
ALTER TABLE image_updates ADD COLUMN blocked_reason TEXT;
ALTER TABLE image_updates ADD COLUMN blocked_policy TEXT;

-- +goose Down
ALTER TABLE image_updates DROP COLUMN blocked_policy;
ALTER TABLE image_updates DROP COLUMN blocked_reason;
