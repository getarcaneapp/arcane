-- +goose Up
ALTER TABLE image_updates ADD COLUMN IF NOT EXISTS blocked_reason text;
ALTER TABLE image_updates ADD COLUMN IF NOT EXISTS blocked_policy text;

-- +goose Down
ALTER TABLE image_updates DROP COLUMN IF EXISTS blocked_policy;
ALTER TABLE image_updates DROP COLUMN IF EXISTS blocked_reason;
