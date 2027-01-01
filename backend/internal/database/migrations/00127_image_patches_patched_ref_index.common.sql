-- +goose Up
-- Patch history pruning looks up newer completed records per patched ref.
CREATE INDEX IF NOT EXISTS idx_image_patches_env_patched_ref ON image_patches(environment_id, patched_ref, status);

-- +goose Down
DROP INDEX IF EXISTS idx_image_patches_env_patched_ref;
