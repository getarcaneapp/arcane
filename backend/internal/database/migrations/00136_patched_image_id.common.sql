-- +goose Up
ALTER TABLE image_patches ADD COLUMN patched_image_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE image_patches DROP COLUMN patched_image_id;
